package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// Config says where the AWS store keeps its data.
type Config struct {
	Region   string // e.g. us-east-2
	Endpoint string // blank for real AWS; http://localstack:4566 for LocalStack
	Table    string // DynamoDB table with a string partition key named "id"
	Bucket   string // S3 bucket
}

// AWS stores each loan as a DynamoDB item and an S3 object with the same
// content. Every write goes to DynamoDB first (its condition checks catch
// duplicates and missing IDs), then to S3. If the S3 step fails, the
// DynamoDB change is undone so the two never disagree.
type AWS struct {
	db     *dynamodb.Client
	s3     *s3.Client
	table  string
	bucket string
}

// NewAWS builds clients from the standard AWS settings (environment
// variables, shared config) plus cfg.
func NewAWS(ctx context.Context, cfg Config) (*AWS, error) {
	awsCfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(cfg.Region))
	if err != nil {
		return nil, fmt.Errorf("load AWS config: %w", err)
	}
	db := dynamodb.NewFromConfig(awsCfg, func(o *dynamodb.Options) {
		if cfg.Endpoint != "" {
			o.BaseEndpoint = aws.String(cfg.Endpoint)
		}
	})
	s3c := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		if cfg.Endpoint != "" {
			o.BaseEndpoint = aws.String(cfg.Endpoint)
			o.UsePathStyle = true // LocalStack serves buckets at host/bucket, not bucket.host
		}
	})
	return &AWS{db: db, s3: s3c, table: cfg.Table, bucket: cfg.Bucket}, nil
}

func (a *AWS) key(id string) map[string]ddbtypes.AttributeValue {
	return map[string]ddbtypes.AttributeValue{"id": &ddbtypes.AttributeValueMemberS{Value: id}}
}

func conditionFailed(err error) bool {
	var ccf *ddbtypes.ConditionalCheckFailedException
	return errors.As(err, &ccf)
}

// putItem writes l to DynamoDB. condition may be "" for an unconditional write.
func (a *AWS) putItem(ctx context.Context, l Loan, condition string) error {
	item, err := attributevalue.MarshalMap(l)
	if err != nil {
		return fmt.Errorf("marshal item: %w", err)
	}
	in := &dynamodb.PutItemInput{TableName: aws.String(a.table), Item: item}
	if condition != "" {
		in.ConditionExpression = aws.String(condition)
	}
	_, err = a.db.PutItem(ctx, in)
	return err
}

func (a *AWS) putObject(ctx context.Context, l Loan) error {
	body, err := json.Marshal(l)
	if err != nil {
		return err
	}
	_, err = a.s3.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(a.bucket),
		Key:         aws.String(ObjectKey(l.ID)),
		Body:        bytes.NewReader(body),
		ContentType: aws.String("application/json"),
	})
	return err
}

// Create saves a new loan, or returns ErrExists.
func (a *AWS) Create(ctx context.Context, l Loan) error {
	err := a.putItem(ctx, l, "attribute_not_exists(id)")
	if conditionFailed(err) {
		return ErrExists
	}
	if err != nil {
		return fmt.Errorf("dynamodb put: %w", err)
	}
	if err := a.putObject(ctx, l); err != nil {
		// Undo the item even if the request was cancelled.
		_, _ = a.db.DeleteItem(context.WithoutCancel(ctx), &dynamodb.DeleteItemInput{
			TableName: aws.String(a.table), Key: a.key(l.ID),
		})
		return fmt.Errorf("s3 put: %w", err)
	}
	return nil
}

// Get reads a loan from DynamoDB, or returns ErrNotFound.
func (a *AWS) Get(ctx context.Context, id string) (Loan, error) {
	out, err := a.db.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(a.table),
		Key:            a.key(id),
		ConsistentRead: aws.Bool(true), // see writes made a moment ago
	})
	if err != nil {
		return Loan{}, fmt.Errorf("dynamodb get: %w", err)
	}
	if len(out.Item) == 0 {
		return Loan{}, ErrNotFound
	}
	var l Loan
	if err := attributevalue.UnmarshalMap(out.Item, &l); err != nil {
		return Loan{}, fmt.Errorf("unmarshal item: %w", err)
	}
	return l, nil
}

// List returns every loan in the table, sorted by ID.
func (a *AWS) List(ctx context.Context) ([]Loan, error) {
	list := []Loan{}
	pages := dynamodb.NewScanPaginator(a.db, &dynamodb.ScanInput{
		TableName:      aws.String(a.table),
		ConsistentRead: aws.Bool(true),
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("dynamodb scan: %w", err)
		}
		var batch []Loan
		if err := attributevalue.UnmarshalListOfMaps(page.Items, &batch); err != nil {
			return nil, fmt.Errorf("unmarshal items: %w", err)
		}
		list = append(list, batch...)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list, nil
}

// Update replaces an existing loan, or returns ErrNotFound.
func (a *AWS) Update(ctx context.Context, l Loan) error {
	old, err := a.Get(ctx, l.ID) // kept so a failed S3 write can be rolled back
	if err != nil {
		return err
	}
	err = a.putItem(ctx, l, "attribute_exists(id)")
	if conditionFailed(err) {
		return ErrNotFound // deleted between the Get and the Put
	}
	if err != nil {
		return fmt.Errorf("dynamodb put: %w", err)
	}
	if err := a.putObject(ctx, l); err != nil {
		_ = a.putItem(context.WithoutCancel(ctx), old, "")
		return fmt.Errorf("s3 put: %w", err)
	}
	return nil
}

// Delete removes a loan's item and object, or returns ErrNotFound.
func (a *AWS) Delete(ctx context.Context, id string) error {
	out, err := a.db.DeleteItem(ctx, &dynamodb.DeleteItemInput{
		TableName:           aws.String(a.table),
		Key:                 a.key(id),
		ConditionExpression: aws.String("attribute_exists(id)"),
		ReturnValues:        ddbtypes.ReturnValueAllOld,
	})
	if conditionFailed(err) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("dynamodb delete: %w", err)
	}
	_, err = a.s3.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(a.bucket), Key: aws.String(ObjectKey(id)),
	})
	if err != nil {
		_, _ = a.db.PutItem(context.WithoutCancel(ctx), &dynamodb.PutItemInput{
			TableName: aws.String(a.table), Item: out.Attributes,
		})
		return fmt.Errorf("s3 delete: %w", err)
	}
	return nil
}

// Ping checks that the table and bucket exist and can be reached.
func (a *AWS) Ping(ctx context.Context) error {
	if _, err := a.db.DescribeTable(ctx, &dynamodb.DescribeTableInput{TableName: aws.String(a.table)}); err != nil {
		return fmt.Errorf("table %q: %w", a.table, err)
	}
	if _, err := a.s3.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(a.bucket)}); err != nil {
		return fmt.Errorf("bucket %q: %w", a.bucket, err)
	}
	return nil
}
