data "archive_file" "add_package" {
  type        = "zip"
  source_dir  = "${var.source_dir}/add"
  output_path = "${path.module}/add_${var.add_function_name}.zip"
  excludes    = ["test_*.py", "__pycache__/*"]
}

resource "aws_lambda_function" "add" {
  function_name    = var.add_function_name
  role             = var.role_arn
  handler          = "app.handler"
  runtime          = "python3.12"
  filename         = data.archive_file.add_package.output_path
  source_code_hash = data.archive_file.add_package.output_base64sha256
  timeout          = 15
  memory_size      = 128

  environment {
    variables = {
      USER_POOL_ID       = var.cognito_user_pool_id
      USER_MAPPING_TABLE = var.user_mapping_table_name
    }
  }

  tags = {
    Project = var.project_name
  }

  depends_on = [aws_cloudwatch_log_group.add]
}

resource "aws_cloudwatch_log_group" "add" {
  name              = "/aws/lambda/${var.add_function_name}"
  retention_in_days = 30

  tags = {
    Project = var.project_name
  }
}

data "archive_file" "remove_package" {
  type        = "zip"
  source_dir  = "${var.source_dir}/remove"
  output_path = "${path.module}/remove_${var.remove_function_name}.zip"
  excludes    = ["test_*.py", "__pycache__/*"]
}

resource "aws_lambda_function" "remove" {
  function_name    = var.remove_function_name
  role             = var.role_arn
  handler          = "app.handler"
  runtime          = "python3.12"
  filename         = data.archive_file.remove_package.output_path
  source_code_hash = data.archive_file.remove_package.output_base64sha256
  timeout          = 15
  memory_size      = 128

  environment {
    variables = {
      USER_POOL_ID       = var.cognito_user_pool_id
      USER_MAPPING_TABLE = var.user_mapping_table_name
    }
  }

  tags = {
    Project = var.project_name
  }

  depends_on = [aws_cloudwatch_log_group.remove]
}

resource "aws_cloudwatch_log_group" "remove" {
  name              = "/aws/lambda/${var.remove_function_name}"
  retention_in_days = 30

  tags = {
    Project = var.project_name
  }
}

locals {
  federated_functions = {
    add-federated    = var.add_federated_function_name
    remove-federated = var.remove_federated_function_name
  }
}

data "archive_file" "federated_package" {
  for_each    = local.federated_functions
  type        = "zip"
  output_path = "${path.module}/${each.key}_${each.value}.zip"

  source {
    content  = file("${var.source_dir}/${each.key}/app.py")
    filename = "app.py"
  }

  source {
    content  = file("${var.source_dir}/federated_common.py")
    filename = "federated_common.py"
  }
}

resource "aws_lambda_function" "federated" {
  for_each         = local.federated_functions
  function_name    = each.value
  role             = var.federated_role_arn
  handler          = "app.handler"
  runtime          = "python3.12"
  filename         = data.archive_file.federated_package[each.key].output_path
  source_code_hash = data.archive_file.federated_package[each.key].output_base64sha256
  timeout          = 15
  memory_size      = 128

  environment {
    variables = {
      USER_POOL_ID             = var.cognito_user_pool_id
      USER_MAPPING_TABLE       = var.user_mapping_table_name
      DEFAULT_DURATION_SECONDS = tostring(var.default_duration_seconds)
      MAX_DURATION_SECONDS     = tostring(var.max_duration_seconds)
    }
  }

  tags = {
    Project = var.project_name
  }

  depends_on = [aws_cloudwatch_log_group.federated]
}

resource "aws_cloudwatch_log_group" "federated" {
  for_each          = local.federated_functions
  name              = "/aws/lambda/${each.value}"
  retention_in_days = 30

  tags = {
    Project = var.project_name
  }
}

