output "name" {
  value = aws_dynamodb_table.this.name
}

output "arn" {
  value = aws_dynamodb_table.this.arn
}

output "gsi1_arn" {
  value = "${aws_dynamodb_table.this.arn}/index/GSI1"
}
