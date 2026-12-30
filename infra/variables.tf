variable "environment" {
  description = "Environment name, used in resource names (dev or prod)."
  type        = string

  validation {
    condition     = contains(["dev", "prod"], var.environment)
    error_message = "environment must be dev or prod."
  }
}

variable "region" {
  type    = string
  default = "us-east-1"
}

variable "name" {
  description = "Base name for resources."
  type        = string
  default     = "shortener"
}

variable "dist_dir" {
  description = "Directory holding the zips produced by `make build` (absolute or relative to infra/)."
  type        = string
  default     = "../dist"
}

variable "base_url" {
  description = "Public base URL put in short links (for example a custom domain). Empty uses the API Gateway domain."
  type        = string
  default     = ""
}

variable "log_retention_days" {
  type    = number
  default = 14
}

variable "alarm_email" {
  description = "Address subscribed to the alarm topic. Empty skips the subscription (it needs a manual confirmation click)."
  type        = string
  default     = ""
}

variable "jwt_issuer" {
  description = "OIDC issuer for the HTTP API JWT authorizer. Empty leaves create/stats/list open."
  type        = string
  default     = ""
}

variable "jwt_audience" {
  type    = list(string)
  default = []
}

variable "stream_mode" {
  description = "PROVISIONED (fixed shards, cheaper when quiet) or ON_DEMAND (no capacity planning)."
  type        = string
  default     = "PROVISIONED"

  validation {
    condition     = contains(["PROVISIONED", "ON_DEMAND"], var.stream_mode)
    error_message = "stream_mode must be PROVISIONED or ON_DEMAND."
  }
}

variable "stream_shard_count" {
  description = "Shards when stream_mode is PROVISIONED."
  type        = number
  default     = 1
}

variable "stream_retention_hours" {
  type    = number
  default = 24
}

variable "stats_retention_days" {
  description = "How long daily counters are kept before DynamoDB TTL removes them."
  type        = number
  default     = 365
}

variable "enable_pitr" {
  type    = bool
  default = false
}

variable "deletion_protection" {
  type    = bool
  default = false
}

variable "api_throttling_rate" {
  type    = number
  default = 50
}

variable "api_throttling_burst" {
  type    = number
  default = 100
}
