// Command create is the Lambda behind POST /links.
package main

import (
	"context"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/kushalk47/serverless-shortener/internal/api"
	"github.com/kushalk47/serverless-shortener/internal/awsconf"
	"github.com/kushalk47/serverless-shortener/internal/logging"
	"github.com/kushalk47/serverless-shortener/internal/shortener"
	"github.com/kushalk47/serverless-shortener/internal/store"
)

func main() {
	log := logging.New("create")
	ctx := context.Background()
	table, err := awsconf.Required("TABLE_NAME")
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
	h := &api.Handler{Svc: shortener.New(st, nil, log), Log: log, BaseURL: os.Getenv("BASE_URL")}
	lambda.Start(h.Create)
}
