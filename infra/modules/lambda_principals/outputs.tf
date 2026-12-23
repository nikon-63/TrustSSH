output "function_name" {
  description = "Name of the principals Lambda function."
  value       = aws_lambda_function.this.function_name
}

output "invoke_arn" {
  description = "Invoke ARN of the principals Lambda function."
  value       = aws_lambda_function.this.invoke_arn
}
