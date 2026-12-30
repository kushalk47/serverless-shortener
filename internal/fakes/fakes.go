// Package fakes provides in-memory test doubles for the store, the click
// publisher, DynamoDB and Kinesis. It is only imported by tests.
package fakes

import (
	"context"
	"sort"
	"strconv"
	"sync"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/kinesis"

	"github.com/kushalk47/serverless-shortener/internal/model"
	"github.com/kushalk47/serverless-shortener/internal/shortener"
)

// MemStore is an in-memory shortener.Store.
type MemStore struct {
	mu     sync.Mutex
	Links  map[string]model.Link
	Counts map[string]map[string]int64 // code -> day -> clicks
	Err    error                       // returned by every call when set
}

func NewMemStore() *MemStore {
	return &MemStore{Links: map[string]model.Link{}, Counts: map[string]map[string]int64{}}
}

func (m *MemStore) PutLink(_ context.Context, l model.Link) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return m.Err
	}
	if _, ok := m.Links[l.Code]; ok {
		return shortener.ErrAliasTaken
	}
	m.Links[l.Code] = l
	return nil
}

func (m *MemStore) GetLink(_ context.Context, code string) (model.Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return model.Link{}, m.Err
	}
	l, ok := m.Links[code]
	if !ok {
		return model.Link{}, shortener.ErrNotFound
	}
	return l, nil
}

func (m *MemStore) DailyCounts(_ context.Context, code, from, to string) ([]model.DailyCount, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return nil, m.Err
	}
	var out []model.DailyCount
	for day, n := range m.Counts[code] {
		if day >= from && day <= to {
			out = append(out, model.DailyCount{Day: day, Clicks: n})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Day < out[j].Day })
	return out, nil
}

func (m *MemStore) LinksByOwner(_ context.Context, owner string, limit int32) ([]model.Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return nil, m.Err
	}
	var out []model.Link
	for _, l := range m.Links {
		if l.Owner == owner {
			out = append(out, l)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if int32(len(out)) > limit {
		out = out[:limit]
	}
	return out, nil
}

// MemPublisher records published click events.
type MemPublisher struct {
	mu     sync.Mutex
	Events []model.ClickEvent
	Err    error
}

func (p *MemPublisher) Publish(_ context.Context, e model.ClickEvent) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.Err != nil {
		return p.Err
	}
	p.Events = append(p.Events, e)
	return nil
}

// FakeDynamo is an in-memory store.DynamoAPI that understands exactly the
// expressions this project issues, and nothing more.
type FakeDynamo struct {
	mu       sync.Mutex
	Items    map[string]map[string]types.AttributeValue
	PageSize int // when > 0, Query returns pages of this size
	Err      error
}

func NewFakeDynamo() *FakeDynamo {
	return &FakeDynamo{Items: map[string]map[string]types.AttributeValue{}}
}

func s(av types.AttributeValue) string {
	if v, ok := av.(*types.AttributeValueMemberS); ok {
		return v.Value
	}
	return ""
}

func n(av types.AttributeValue) int64 {
	if v, ok := av.(*types.AttributeValueMemberN); ok {
		x, _ := strconv.ParseInt(v.Value, 10, 64)
		return x
	}
	return 0
}

func id(key map[string]types.AttributeValue) string { return s(key["PK"]) + "|" + s(key["SK"]) }

func (f *FakeDynamo) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	k := id(in.Item)
	if in.ConditionExpression != nil && *in.ConditionExpression == "attribute_not_exists(PK)" {
		if _, ok := f.Items[k]; ok {
			return nil, &types.ConditionalCheckFailedException{}
		}
	}
	f.Items[k] = in.Item
	return &dynamodb.PutItemOutput{}, nil
}

func (f *FakeDynamo) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	return &dynamodb.GetItemOutput{Item: f.Items[id(in.Key)]}, nil
}

func (f *FakeDynamo) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	k := id(in.Key)
	it := f.Items[k]
	if it == nil {
		it = map[string]types.AttributeValue{"PK": in.Key["PK"], "SK": in.Key["SK"]}
	}
	cur := n(it["clicks"]) + n(in.ExpressionAttributeValues[":n"])
	it["clicks"] = &types.AttributeValueMemberN{Value: strconv.FormatInt(cur, 10)}
	it["ttl"] = in.ExpressionAttributeValues[":ttl"]
	f.Items[k] = it
	return &dynamodb.UpdateItemOutput{}, nil
}

func (f *FakeDynamo) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	type row struct {
		sortKey string
		item    map[string]types.AttributeValue
	}
	var rows []row
	onIndex := in.IndexName != nil
	for _, it := range f.Items {
		if onIndex {
			if s(it["GSI1PK"]) == s(in.ExpressionAttributeValues[":o"]) {
				rows = append(rows, row{s(it["GSI1SK"]), it})
			}
			continue
		}
		sk := s(it["SK"])
		if s(it["PK"]) == s(in.ExpressionAttributeValues[":pk"]) &&
			sk >= s(in.ExpressionAttributeValues[":from"]) && sk <= s(in.ExpressionAttributeValues[":to"]) {
			rows = append(rows, row{sk, it})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].sortKey < rows[j].sortKey })
	if in.ScanIndexForward != nil && !*in.ScanIndexForward {
		for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
			rows[i], rows[j] = rows[j], rows[i]
		}
	}
	if in.ExclusiveStartKey != nil {
		after := id(in.ExclusiveStartKey)
		for i, r := range rows {
			if id(r.item) == after {
				rows = rows[i+1:]
				break
			}
		}
	}
	limit := len(rows)
	if f.PageSize > 0 && f.PageSize < limit {
		limit = f.PageSize
	}
	if in.Limit != nil && int(*in.Limit) < limit {
		limit = int(*in.Limit)
	}
	out := &dynamodb.QueryOutput{}
	for _, r := range rows[:limit] {
		out.Items = append(out.Items, r.item)
	}
	if limit < len(rows) {
		last := rows[limit-1].item
		out.LastEvaluatedKey = map[string]types.AttributeValue{"PK": last["PK"], "SK": last["SK"]}
	}
	return out, nil
}

// FakeKinesis records PutRecord calls.
type FakeKinesis struct {
	mu      sync.Mutex
	Records []*kinesis.PutRecordInput
	Err     error
}

func (k *FakeKinesis) PutRecord(_ context.Context, in *kinesis.PutRecordInput, _ ...func(*kinesis.Options)) (*kinesis.PutRecordOutput, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.Err != nil {
		return nil, k.Err
	}
	k.Records = append(k.Records, in)
	return &kinesis.PutRecordOutput{}, nil
}
