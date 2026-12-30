variable "name" {
  description = "Table name."
  type        = string
}

variable "point_in_time_recovery" {
  description = "Enable point-in-time recovery (adds cost, recommended for prod)."
  type        = bool
  default     = false
}

variable "deletion_protection" {
  description = "Block table deletion."
  type        = bool
  default     = false
}

variable "kms_key_arn" {
  description = "Customer-managed KMS key; null keeps the default AWS-managed encryption."
  type        = string
  default     = null
}

variable "tags" {
  type    = map(string)
  default = {}
}
