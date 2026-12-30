variable "name" {
  type = string
}

variable "region" {
  type = string
}

variable "api_id" {
  type = string
}

variable "api_stage" {
  type = string
}

variable "function_names" {
  description = "Lambda function names to chart, keyed by short label."
  type        = map(string)
}

variable "table_name" {
  type = string
}

variable "stream_name" {
  type = string
}
