output "api_endpoint" {
  description = "Base URL of the HTTP API."
  value       = module.api.endpoint
}

output "table_name" {
  value = module.table.name
}

output "stream_name" {
  value = aws_kinesis_stream.clicks.name
}

output "alarm_topic_arn" {
  value = aws_sns_topic.alarms.arn
}

output "dashboard_name" {
  value = module.monitoring.dashboard_name
}
