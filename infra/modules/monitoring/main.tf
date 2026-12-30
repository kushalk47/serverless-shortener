locals {
  fn_metric = { for label, fn in var.function_names : label => fn }

  lambda_widget = {
    for metric in ["Invocations", "Errors", "Throttles"] : metric => [
      for label, fn in local.fn_metric : ["AWS/Lambda", metric, "FunctionName", fn, { label = label }]
    ]
  }

  api_dims = ["ApiId", var.api_id, "Stage", var.api_stage]
}

resource "aws_cloudwatch_dashboard" "this" {
  dashboard_name = var.name

  dashboard_body = jsonencode({
    widgets = [
      {
        type = "metric", x = 0, y = 0, width = 12, height = 6
        properties = {
          title  = "API requests and errors"
          region = var.region
          stat   = "Sum"
          period = 60
          metrics = [
            concat(["AWS/ApiGateway", "Count"], local.api_dims, [{ label = "requests" }]),
            concat(["AWS/ApiGateway", "4xx"], local.api_dims, [{ label = "4xx" }]),
            concat(["AWS/ApiGateway", "5xx"], local.api_dims, [{ label = "5xx" }]),
          ]
        }
      },
      {
        type = "metric", x = 12, y = 0, width = 12, height = 6
        properties = {
          title  = "API latency (p50 / p99, ms)"
          region = var.region
          period = 60
          metrics = [
            concat(["AWS/ApiGateway", "Latency"], local.api_dims, [{ stat = "p50", label = "p50" }]),
            concat(["AWS/ApiGateway", "Latency"], local.api_dims, [{ stat = "p99", label = "p99" }]),
          ]
        }
      },
      {
        type = "metric", x = 0, y = 6, width = 8, height = 6
        properties = {
          title   = "Lambda invocations"
          region  = var.region
          stat    = "Sum"
          period  = 60
          metrics = local.lambda_widget["Invocations"]
        }
      },
      {
        type = "metric", x = 8, y = 6, width = 8, height = 6
        properties = {
          title   = "Lambda errors"
          region  = var.region
          stat    = "Sum"
          period  = 60
          metrics = local.lambda_widget["Errors"]
        }
      },
      {
        type = "metric", x = 16, y = 6, width = 8, height = 6
        properties = {
          title   = "Lambda throttles"
          region  = var.region
          stat    = "Sum"
          period  = 60
          metrics = local.lambda_widget["Throttles"]
        }
      },
      {
        type = "metric", x = 0, y = 12, width = 12, height = 6
        properties = {
          title  = "Click pipeline lag (Kinesis iterator age, ms)"
          region = var.region
          stat   = "Maximum"
          period = 60
          metrics = [
            ["AWS/Kinesis", "GetRecords.IteratorAgeMilliseconds", "StreamName", var.stream_name],
          ]
        }
      },
      {
        type = "metric", x = 12, y = 12, width = 12, height = 6
        properties = {
          title  = "DynamoDB consumed capacity"
          region = var.region
          stat   = "Sum"
          period = 60
          metrics = [
            ["AWS/DynamoDB", "ConsumedReadCapacityUnits", "TableName", var.table_name],
            ["AWS/DynamoDB", "ConsumedWriteCapacityUnits", "TableName", var.table_name],
          ]
        }
      },
    ]
  })
}
