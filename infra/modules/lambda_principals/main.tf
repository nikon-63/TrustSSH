data "archive_file" "package" {
  type        = "zip"
  source_file = "${var.source_dir}/app.py"
  output_path = "${path.module}/${var.function_name}.zip"
}

resource "aws_lambda_function" "this" {
  function_name    = var.function_name
  role             = var.role_arn
  handler          = "app.handler"
  runtime          = "python3.12"
  filename         = data.archive_file.package.output_path
  source_code_hash = data.archive_file.package.output_base64sha256
  timeout          = 15
  memory_size      = 128

  environment {
    variables = {
      USER_MAPPING_TABLE = var.user_mapping_table_name
    }
  }

  tags = {
    Project = var.project_name
  }

  depends_on = [aws_cloudwatch_log_group.this]
}

resource "aws_cloudwatch_log_group" "this" {
  name              = "/aws/lambda/${var.function_name}"
  retention_in_days = 30

  tags = {
    Project = var.project_name
  }
}
