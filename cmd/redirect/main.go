// Command redirect is the Lambda behind GET /{code}.
package main

import (
	"context"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/kinesis"

	"github.com/kushalk47/serverless-shortener/internal/api"
	"github.com/kushalk47/serverless-shortener/internal/awsconf"
	"github.com/kushalk47/serverless-shortener/internal/events"
	"github.com/kushalk47/serverless-shortener/internal/logging"
	"github.com/kushalk47/serverless-shortener/internal/shortener"
	"github.com/kushalk47/serverless-shortener/internal/store"
)

func main() {
	log := logging.New("redirect")
	ctx := context.Background()
	table, err := awsconf.Required("TABLE_NAME")
	if err != nil {
		log.Error("startup failed", "error", err)
		os.Exit(1)
	}
	stream, err := awsconf.Required("STREAM_NAME")
	if err != nil {
		log.Error("startup failed", "error", err)
		os.Exit(1)
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		log.Error("load aws config", "error", err)
		os.Exit(1)
	}
	st := &store.Dynamo{DB: dynamodb.NewFromConfig(cfg), Table: table}
	pub := &events.Kinesis{Client: kinesis.NewFromConfig(cfg), Stream: stream}
	h := &api.Handler{Svc: shortener.New(st, pub, log), Log: log}
	lambda.Start(h.Redirect)
}
