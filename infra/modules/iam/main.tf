data "aws_iam_policy_document" "lambda_assume_role" {
  statement {
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "signer" {
  name               = var.signer_role_name
  assume_role_policy = data.aws_iam_policy_document.lambda_assume_role.json

  tags = {
    Project = var.project_name
  }
}

resource "aws_iam_role_policy_attachment" "basic_execution" {
  role       = aws_iam_role.signer.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AWSLambdaBasicExecutionRole"
}

data "aws_iam_policy_document" "signer" {
  statement {
    sid = "ReadUserMappings"
    actions = [
      "dynamodb:GetItem",
      "dynamodb:Query",
    ]
    resources = [var.user_mapping_table_arn]
  }

  statement {
    sid = "WriteAuditEvents"
    actions = [
      "dynamodb:PutItem",
    ]
    resources = [var.audit_events_table_arn]
  }

  statement {
    sid = "ReadCAPrivateKeyParameter"
    actions = [
      "ssm:GetParameter",
    ]
    resources = [var.ca_private_key_parameter_arn]
  }
}

resource "aws_iam_policy" "signer" {
  name        = "${var.signer_role_name}-policy"
  description = "Least-privilege policy for the TrustSSH signer Lambda."
  policy      = data.aws_iam_policy_document.signer.json

  tags = {
    Project = var.project_name
  }
}

resource "aws_iam_role_policy_attachment" "signer" {
  role       = aws_iam_role.signer.name
  policy_arn = aws_iam_policy.signer.arn
}

resource "aws_iam_role" "users" {
  name               = var.users_role_name
  assume_role_policy = data.aws_iam_policy_document.lambda_assume_role.json

  tags = {
    Project = var.project_name
  }
}

resource "aws_iam_role_policy_attachment" "users_basic_execution" {
  role       = aws_iam_role.users.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AWSLambdaBasicExecutionRole"
}

data "aws_iam_policy_document" "users" {
  statement {
    sid = "ManageCognitoUsers"
    actions = [
      "cognito-idp:AdminCreateUser",
      "cognito-idp:AdminDeleteUser",
    ]
    resources = [var.cognito_user_pool_arn]
  }

  statement {
    sid = "WriteUserMappings"
    actions = [
      "dynamodb:PutItem",
      "dynamodb:GetItem",
      "dynamodb:DeleteItem",
    ]
    resources = [var.user_mapping_table_arn]
  }
}

resource "aws_iam_policy" "users" {
  name        = "${var.users_role_name}-policy"
  description = "Least-privilege policy for the TrustSSH users Lambda."
  policy      = data.aws_iam_policy_document.users.json

  tags = {
    Project = var.project_name
  }
}

resource "aws_iam_role_policy_attachment" "users" {
  role       = aws_iam_role.users.name
  policy_arn = aws_iam_policy.users.arn
}

resource "aws_iam_role" "federated_users" {
  name               = var.federated_users_role_name
  assume_role_policy = data.aws_iam_policy_document.lambda_assume_role.json

  tags = {
    Project = var.project_name
  }
}

resource "aws_iam_role_policy_attachment" "federated_users_basic_execution" {
  role       = aws_iam_role.federated_users.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AWSLambdaBasicExecutionRole"
}

data "aws_iam_policy_document" "federated_users" {
  statement {
    sid       = "ReadCognitoUsers"
    actions   = ["cognito-idp:ListUsers", "cognito-idp:AdminGetUser"]
    resources = [var.cognito_user_pool_arn]
  }

  statement {
    sid       = "UpdateUserMappings"
    actions   = ["dynamodb:UpdateItem"]
    resources = [var.user_mapping_table_arn]
  }
}

resource "aws_iam_policy" "federated_users" {
  name        = "${var.federated_users_role_name}-policy"
  description = "Read federated Cognito profiles and manage TrustSSH SSH access."
  policy      = data.aws_iam_policy_document.federated_users.json

  tags = {
    Project = var.project_name
  }
}

resource "aws_iam_role_policy_attachment" "federated_users" {
  role       = aws_iam_role.federated_users.name
  policy_arn = aws_iam_policy.federated_users.arn
}

resource "aws_iam_role" "principals" {
  name               = var.principals_role_name
  assume_role_policy = data.aws_iam_policy_document.lambda_assume_role.json

  tags = {
    Project = var.project_name
  }
}

resource "aws_iam_role_policy_attachment" "principals_basic_execution" {
  role       = aws_iam_role.principals.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AWSLambdaBasicExecutionRole"
}

data "aws_iam_policy_document" "principals" {
  statement {
    sid       = "ReadUserMapping"
    actions   = ["dynamodb:GetItem"]
    resources = [var.user_mapping_table_arn]
  }
}

resource "aws_iam_policy" "principals" {
  name        = "${var.principals_role_name}-policy"
  description = "Read-only access to TrustSSH user mappings."
  policy      = data.aws_iam_policy_document.principals.json

  tags = {
    Project = var.project_name
  }
}

resource "aws_iam_role_policy_attachment" "principals" {
  role       = aws_iam_role.principals.name
  policy_arn = aws_iam_policy.principals.arn
}
