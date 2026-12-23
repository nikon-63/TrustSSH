variable "project_name" {
  description = "Short project name used for tags."
  type        = string
}

variable "function_name" {
  description = "Name of the principals Lambda function."
  type        = string
}

variable "source_dir" {
  description = "Path to the principals Lambda source directory."
  type        = string
}

variable "role_arn" {
  description = "IAM role ARN for the principals Lambda function."
  type        = string
}

variable "user_mapping_table_name" {
  description = "Name of the DynamoDB user mapping table."
  type        = string
}
