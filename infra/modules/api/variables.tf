variable "name" {
  type = string
}

variable "routes" {
  description = "Map keyed by route key (for example \"GET /{code}\"). `protected` routes require the JWT authorizer when one is configured."
  type = map(object({
    function_name = string
    invoke_arn    = string
    protected     = bool
  }))
}

variable "jwt_issuer" {
  description = "OIDC issuer URL. Leave empty to run without an authorizer."
  type        = string
  default     = ""
}

variable "jwt_audience" {
  type    = list(string)
  default = []
}

variable "throttling_burst_limit" {
  type    = number
  default = 100
}

variable "throttling_rate_limit" {
  type    = number
  default = 50
}

variable "log_retention_days" {
  type    = number
  default = 14
}

variable "alarm_topic_arns" {
  type    = list(string)
  default = []
}

variable "error_rate_threshold_percent" {
  description = "5xx responses as a percentage of all requests that trigger the alarm."
  type        = number
  default     = 5
}

variable "tags" {
  type    = map(string)
  default = {}
}
