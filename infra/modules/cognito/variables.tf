variable "project_name" {
  description = "Short project name used for tags."
  type        = string
}

variable "user_pool_name" {
  description = "Name of the Cognito User Pool."
  type        = string
}

variable "app_client_name" {
  description = "Name of the Cognito app client."
  type        = string
}

variable "cognito_domain_prefix" {
  description = "Hosted UI domain prefix. Must be unique within the AWS region."
  type        = string
}

variable "callback_urls" {
  description = "Allowed OAuth callback URLs."
  type        = list(string)
}

variable "logout_urls" {
  description = "Allowed OAuth logout URLs."
  type        = list(string)
}

variable "access_token_validity" {
  description = "Access token lifetime in minutes."
  type        = number
}

variable "id_token_validity" {
  description = "ID token lifetime in minutes."
  type        = number
}

variable "refresh_token_validity" {
  description = "Refresh token lifetime in days."
  type        = number
}

variable "oidc_providers" {
  description = "Optional OIDC identity providers keyed by provider name."
  type = map(object({
    issuer_url    = string
    client_id     = string
    client_secret = string
  }))
  sensitive = true
  default   = {}

  validation {
    condition = alltrue([
      for name, provider in var.oidc_providers :
      upper(name) != "COGNITO" && startswith(provider.issuer_url, "https://") && trimspace(provider.client_id) != "" && trimspace(provider.client_secret) != ""
    ])
    error_message = "OIDC providers must have a name other than COGNITO, an HTTPS issuer URL, a non-empty client ID and a non-empty client secret."
  }
}
