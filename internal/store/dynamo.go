// Package store implements the DynamoDB single-table design.
//
//	Link meta      PK=LINK#<code>   SK=META        GSI1PK=OWNER#<owner> GSI1SK=<created_at>#<code>  ttl=<expiry>
//	Daily counter  PK=LINK#<code>   SK=DAY#<date>  clicks=<n>                                       ttl=<retention>
//
// One partition per link means "link + its stats" is a single Query, and the
// GSI answers "what links does this owner have" without a scan.
package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/kushalk47/serverless-shortener/internal/model"
	"github.com/kushalk47/serverless-shortener/internal/shortener"
)

// DynamoAPI is the subset of *dynamodb.Client used here, so tests can fake it.
type DynamoAPI interface {
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	UpdateItem(ctx context.Context, in *dynamodb.UpdateItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error)
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
}

const (
	// OwnerIndex is the name of the GSI used for owner lookups.
	OwnerIndex = "GSI1"

	metaSK    = "META"
	daySKPref = "DAY#"
)

// Dynamo implements shortener.Store and aggregator.Counter.
type Dynamo struct {
	DB    DynamoAPI
	Table string
	// StatsRetention is how long a daily counter item lives before TTL removes it.
	StatsRetention time.Duration
}

// linkItem is the stored shape of a link.
type linkItem struct {
	PK        string `dynamodbav:"PK"`
	SK        string `dynamodbav:"SK"`
	GSI1PK    string `dynamodbav:"GSI1PK"`
	GSI1SK    string `dynamodbav:"GSI1SK"`
	Code      string `dynamodbav:"code"`
	URL       string `dynamodbav:"url"`
	Owner     string `dynamodbav:"owner"`
	CreatedAt string `dynamodbav:"created_at"`
	ExpiresAt int64  `dynamodbav:"ttl,omitempty"` // epoch seconds, DynamoDB TTL attribute
}

func linkPK(code string) string { return "LINK#" + code }

// PutLink inserts the link with a conditional write so a code is never overwritten.
func (d *Dynamo) PutLink(ctx context.Context, l model.Link) error {
	it := linkItem{
		PK: linkPK(l.Code), SK: metaSK,
		GSI1PK: "OWNER#" + l.Owner, GSI1SK: l.CreatedAt.UTC().Format(time.RFC3339Nano) + "#" + l.Code,
		Code: l.Code, URL: l.URL, Owner: l.Owner,
		CreatedAt: l.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
	if l.ExpiresAt != nil {
		it.ExpiresAt = l.ExpiresAt.Unix()
	}
	av, err := attributevalue.MarshalMap(it)
	if err != nil {
		return fmt.Errorf("marshal link: %w", err)
	}
	_, err = d.DB.PutItem(ctx, &dynamodb.PutItemInput{
		TableName:           aws.String(d.Table),
		Item:                av,
		ConditionExpression: aws.String("attribute_not_exists(PK)"),
	})
	var ccf *types.ConditionalCheckFailedException
	if errors.As(err, &ccf) {
		return shortener.ErrAliasTaken
	}
	if err != nil {
		return fmt.Errorf("put link: %w", err)
	}
	return nil
}

// GetLink fetches a link by code.
func (d *Dynamo) GetLink(ctx context.Context, code string) (model.Link, error) {
	out, err := d.DB.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(d.Table),
		Key: map[string]types.AttributeValue{
			"PK": &types.AttributeValueMemberS{Value: linkPK(code)},
			"SK": &types.AttributeValueMemberS{Value: metaSK},
		},
	})
	if err != nil {
		return model.Link{}, fmt.Errorf("get link: %w", err)
	}
	if len(out.Item) == 0 {
		return model.Link{}, shortener.ErrNotFound
	}
	return itemToLink(out.Item)
}

func itemToLink(av map[string]types.AttributeValue) (model.Link, error) {
	var it linkItem
	if err := attributevalue.UnmarshalMap(av, &it); err != nil {
		return model.Link{}, fmt.Errorf("unmarshal link: %w", err)
	}
	created, err := time.Parse(time.RFC3339Nano, it.CreatedAt)
	if err != nil {
		return model.Link{}, fmt.Errorf("parse created_at: %w", err)
	}
	l := model.Link{Code: it.Code, URL: it.URL, Owner: it.Owner, CreatedAt: created}
	if it.ExpiresAt > 0 {
		t := time.Unix(it.ExpiresAt, 0).UTC()
		l.ExpiresAt = &t
	}
	return l, nil
}

// IncrementDaily atomically adds n clicks to the (code, day) counter.
// ADD creates the item when missing, so no read-modify-write is needed.
func (d *Dynamo) IncrementDaily(ctx context.Context, code, day string, n int64) error {
	t, err := time.Parse(model.DayFormat, day)
	if err != nil {
		return fmt.Errorf("bad day %q: %w", day, err)
	}
	ttl := t.Add(d.StatsRetention).Unix()
	_, err = d.DB.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(d.Table),
		Key: map[string]types.AttributeValue{
			"PK": &types.AttributeValueMemberS{Value: linkPK(code)},
			"SK": &types.AttributeValueMemberS{Value: daySKPref + day},
		},
		UpdateExpression:         aws.String("ADD clicks :n SET #ttl = :ttl"),
		ExpressionAttributeNames: map[string]string{"#ttl": "ttl"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":n":   &types.AttributeValueMemberN{Value: strconv.FormatInt(n, 10)},
			":ttl": &types.AttributeValueMemberN{Value: strconv.FormatInt(ttl, 10)},
		},
	})
	if err != nil {
		return fmt.Errorf("increment daily: %w", err)
	}
	return nil
}

// DailyCounts reads the day items between from and to inclusive.
func (d *Dynamo) DailyCounts(ctx context.Context, code, from, to string) ([]model.DailyCount, error) {
	var out []model.DailyCount
	var start map[string]types.AttributeValue
	for {
		res, err := d.DB.Query(ctx, &dynamodb.QueryInput{
			TableName:              aws.String(d.Table),
			KeyConditionExpression: aws.String("PK = :pk AND SK BETWEEN :from AND :to"),
			ExpressionAttributeValues: map[string]types.AttributeValue{
				":pk":   &types.AttributeValueMemberS{Value: linkPK(code)},
				":from": &types.AttributeValueMemberS{Value: daySKPref + from},
				":to":   &types.AttributeValueMemberS{Value: daySKPref + to},
			},
			ExclusiveStartKey: start,
		})
		if err != nil {
			return nil, fmt.Errorf("query daily counts: %w", err)
		}
		for _, it := range res.Items {
			var row struct {
				SK     string `dynamodbav:"SK"`
				Clicks int64  `dynamodbav:"clicks"`
			}
			if err := attributevalue.UnmarshalMap(it, &row); err != nil {
				return nil, fmt.Errorf("unmarshal daily count: %w", err)
			}
			out = append(out, model.DailyCount{Day: strings.TrimPrefix(row.SK, daySKPref), Clicks: row.Clicks})
		}
		if len(res.LastEvaluatedKey) == 0 {
			return out, nil
		}
		start = res.LastEvaluatedKey
	}
}

// LinksByOwner queries the owner GSI, newest first.
func (d *Dynamo) LinksByOwner(ctx context.Context, owner string, limit int32) ([]model.Link, error) {
	res, err := d.DB.Query(ctx, &dynamodb.QueryInput{
		TableName:              aws.String(d.Table),
		IndexName:              aws.String(OwnerIndex),
		KeyConditionExpression: aws.String("GSI1PK = :o"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":o": &types.AttributeValueMemberS{Value: "OWNER#" + owner},
		},
		ScanIndexForward: aws.Bool(false),
		Limit:            aws.Int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("query owner index: %w", err)
	}
	links := make([]model.Link, 0, len(res.Items))
	for _, it := range res.Items {
		l, err := itemToLink(it)
		if err != nil {
			return nil, err
		}
		links = append(links, l)
	}
	return links, nil
}
