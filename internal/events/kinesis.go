// Package events publishes click events to Kinesis.
package events

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kinesis"

	"github.com/kushalk47/serverless-shortener/internal/model"
)

// KinesisAPI is the subset of *kinesis.Client used here.
type KinesisAPI interface {
	PutRecord(ctx context.Context, in *kinesis.PutRecordInput, opts ...func(*kinesis.Options)) (*kinesis.PutRecordOutput, error)
}

// Kinesis implements shortener.Publisher.
type Kinesis struct {
	Client KinesisAPI
	Stream string
}

// Publish writes one click. The partition key is the link code so all clicks
// of a link land on the same shard and stay ordered.
func (k *Kinesis) Publish(ctx context.Context, e model.ClickEvent) error {
	data, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("marshal click: %w", err)
	}
	_, err = k.Client.PutRecord(ctx, &kinesis.PutRecordInput{
		StreamName:   aws.String(k.Stream),
		PartitionKey: aws.String(e.Code),
		Data:         data,
	})
	if err != nil {
		return fmt.Errorf("put record: %w", err)
	}
	return nil
}
