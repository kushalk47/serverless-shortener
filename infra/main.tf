locals {
  prefix = "${var.name}-${var.environment}"
}

# ---------------------------------------------------------------- data plane

module "table" {
  source                 = "./modules/dynamodb"
  name                   = local.prefix
  point_in_time_recovery = var.enable_pitr
  deletion_protection    = var.deletion_protection
}

resource "aws_kinesis_stream" "clicks" {
  name             = "${local.prefix}-clicks"
  retention_period = var.stream_retention_hours
  encryption_type  = "KMS"
  kms_key_id       = "alias/aws/kinesis"

  shard_count = var.stream_mode == "PROVISIONED" ? var.stream_shard_count : null

  stream_mode_details {
    stream_mode = var.stream_mode
  }
}

# Batches the aggregator gives up on land here instead of blocking the shard.
resource "aws_sqs_queue" "clicks_dlq" {
  name                      = "${local.prefix}-clicks-dlq"
  message_retention_seconds = 1209600
  sqs_managed_sse_enabled   = true
}

# ---------------------------------------------------------------- alerting

resource "aws_sns_topic" "alarms" {
  name = "${local.prefix}-alarms"
}

data "aws_caller_identity" "current" {}

data "aws_iam_policy_document" "alarms_topic" {
  statement {
    sid       = "AllowCloudWatchAlarmsToPublish"
    actions   = ["sns:Publish"]
    resources = [aws_sns_topic.alarms.arn]
    principals {
      type        = "Service"
      identifiers = ["cloudwatch.amazonaws.com"]
    }
    condition {
      test     = "StringEquals"
      variable = "aws:SourceAccount"
      values   = [data.aws_caller_identity.current.account_id]
    }
  }
}

resource "aws_sns_topic_policy" "alarms" {
  arn    = aws_sns_topic.alarms.arn
  policy = data.aws_iam_policy_document.alarms_topic.json
}

resource "aws_sns_topic_subscription" "email" {
  count     = var.alarm_email == "" ? 0 : 1
  topic_arn = aws_sns_topic.alarms.arn
  protocol  = "email"
  endpoint  = var.alarm_email
}

# ---------------------------------------------------------------- functions

module "create" {
  source             = "./modules/lambda"
  name               = "${local.prefix}-create"
  zip_path           = "${var.dist_dir}/create.zip"
  log_retention_days = var.log_retention_days
  alarm_topic_arns   = [aws_sns_topic.alarms.arn]

  environment = {
    TABLE_NAME = module.table.name
    BASE_URL   = var.base_url
  }

  policy_statements = [{
    sid       = "CreateLinks"
    actions   = ["dynamodb:PutItem"]
    resources = [module.table.arn]
  }]
}

module "redirect" {
  source             = "./modules/lambda"
  name               = "${local.prefix}-redirect"
  zip_path           = "${var.dist_dir}/redirect.zip"
  log_retention_days = var.log_retention_days
  alarm_topic_arns   = [aws_sns_topic.alarms.arn]

  environment = {
    TABLE_NAME  = module.table.name
    STREAM_NAME = aws_kinesis_stream.clicks.name
  }

  policy_statements = [
    {
      sid       = "ReadLinks"
      actions   = ["dynamodb:GetItem"]
      resources = [module.table.arn]
    },
    {
      sid       = "PublishClicks"
      actions   = ["kinesis:PutRecord"]
      resources = [aws_kinesis_stream.clicks.arn]
    },
  ]
}

module "stats" {
  source             = "./modules/lambda"
  name               = "${local.prefix}-stats"
  zip_path           = "${var.dist_dir}/stats.zip"
  log_retention_days = var.log_retention_days
  alarm_topic_arns   = [aws_sns_topic.alarms.arn]

  environment = {
    TABLE_NAME = module.table.name
  }

  policy_statements = [{
    sid       = "ReadLinksAndStats"
    actions   = ["dynamodb:GetItem", "dynamodb:Query"]
    resources = [module.table.arn, module.table.gsi1_arn]
  }]
}

module "aggregator" {
  source             = "./modules/lambda"
  name               = "${local.prefix}-aggregator"
  zip_path           = "${var.dist_dir}/aggregator.zip"
  timeout            = 30
  log_retention_days = var.log_retention_days
  alarm_topic_arns   = [aws_sns_topic.alarms.arn]

  environment = {
    TABLE_NAME           = module.table.name
    STATS_RETENTION_DAYS = tostring(var.stats_retention_days)
  }

  policy_statements = [
    {
      sid       = "UpdateCounters"
      actions   = ["dynamodb:UpdateItem"]
      resources = [module.table.arn]
    },
    {
      sid = "ConsumeClickStream"
      actions = [
        "kinesis:GetRecords",
        "kinesis:GetShardIterator",
        "kinesis:DescribeStream",
        "kinesis:DescribeStreamSummary",
        "kinesis:ListShards",
      ]
      resources = [aws_kinesis_stream.clicks.arn]
    },
    {
      sid       = "ListStreams"
      actions   = ["kinesis:ListStreams"]
      resources = ["*"]
    },
    {
      sid       = "SendFailedBatchesToDLQ"
      actions   = ["sqs:SendMessage"]
      resources = [aws_sqs_queue.clicks_dlq.arn]
    },
  ]
}

resource "aws_lambda_event_source_mapping" "clicks" {
  event_source_arn  = aws_kinesis_stream.clicks.arn
  function_name     = module.aggregator.arn
  starting_position = "LATEST"

  batch_size                         = 100
  maximum_batching_window_in_seconds = 5
  parallelization_factor             = 1
  function_response_types            = ["ReportBatchItemFailures"]
  bisect_batch_on_function_error     = true
  maximum_retry_attempts             = 3
  maximum_record_age_in_seconds      = 3600

  destination_config {
    on_failure {
      destination_arn = aws_sqs_queue.clicks_dlq.arn
    }
  }
}

# Consumer falling behind means the stats endpoint is serving stale numbers.
resource "aws_cloudwatch_metric_alarm" "iterator_age" {
  alarm_name          = "${local.prefix}-click-pipeline-lag"
  alarm_description   = "Aggregator is more than 5 minutes behind the click stream"
  namespace           = "AWS/Kinesis"
  metric_name         = "GetRecords.IteratorAgeMilliseconds"
  dimensions          = { StreamName = aws_kinesis_stream.clicks.name }
  statistic           = "Maximum"
  period              = 60
  evaluation_periods  = 5
  threshold           = 300000
  comparison_operator = "GreaterThanThreshold"
  treat_missing_data  = "notBreaching"
  alarm_actions       = [aws_sns_topic.alarms.arn]
  ok_actions          = [aws_sns_topic.alarms.arn]
}

# ---------------------------------------------------------------------- API

module "api" {
  source                 = "./modules/api"
  name                   = local.prefix
  jwt_issuer             = var.jwt_issuer
  jwt_audience           = var.jwt_audience
  log_retention_days     = var.log_retention_days
  alarm_topic_arns       = [aws_sns_topic.alarms.arn]
  throttling_rate_limit  = var.api_throttling_rate
  throttling_burst_limit = var.api_throttling_burst

  routes = {
    "POST /links" = {
      function_name = module.create.function_name
      invoke_arn    = module.create.invoke_arn
      protected     = true
    }
    "GET /links" = {
      function_name = module.stats.function_name
      invoke_arn    = module.stats.invoke_arn
      protected     = true
    }
    "GET /links/{code}/stats" = {
      function_name = module.stats.function_name
      invoke_arn    = module.stats.invoke_arn
      protected     = true
    }
    "GET /{code}" = {
      function_name = module.redirect.function_name
      invoke_arn    = module.redirect.invoke_arn
      protected     = false
    }
  }
}

module "monitoring" {
  source = "./modules/monitoring"
  name   = local.prefix
  region = var.region

  api_id      = module.api.id
  api_stage   = module.api.stage_name
  table_name  = module.table.name
  stream_name = aws_kinesis_stream.clicks.name

  function_names = {
    create     = module.create.function_name
    redirect   = module.redirect.function_name
    stats      = module.stats.function_name
    aggregator = module.aggregator.function_name
  }
}
