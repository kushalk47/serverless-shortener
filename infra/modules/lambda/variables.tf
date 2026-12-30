variable "name" {
  description = "Function name (also used for the role and log group)."
  type        = string
}

variable "zip_path" {
  description = "Path to the deployment zip containing a `bootstrap` binary."
  type        = string
}

variable "handler" {
  type    = string
  default = "bootstrap"
}

variable "runtime" {
  type    = string
  default = "provided.al2023"
}

variable "architectures" {
  type    = list(string)
  default = ["arm64"]
}

variable "memory_size" {
  type    = number
  default = 128
}

variable "timeout" {
  type    = number
  default = 5
}

variable "reserved_concurrency" {
  description = "Reserved concurrent executions; -1 means unreserved."
  type        = number
  default     = -1
}

variable "environment" {
  type    = map(string)
  default = {}
}

variable "policy_statements" {
  description = "Least-privilege statements for this function. Logging permissions are added automatically and scoped to the function's log group."
  type = list(object({
    sid       = string
    actions   = list(string)
    resources = list(string)
  }))
  default = []
}

variable "log_retention_days" {
  type    = number
  default = 14
}

variable "alarm_topic_arns" {
  description = "SNS topics notified by the error and throttle alarms."
  type        = list(string)
  default     = []
}

variable "error_alarm_threshold" {
  description = "Errors per minute that trigger the alarm."
  type        = number
  default     = 1
}

variable "tags" {
  type    = map(string)
  default = {}
}
