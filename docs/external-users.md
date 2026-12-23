# External Users and OIDC Federation

TrustSSH supports authentication through external OpenID Connect (OIDC) identity providers. This allows users to sign in with an existing account, such as an account in a separate Amazon Cognito user pool used for single sign-on (SSO).

External authentication is optional. Native TrustSSH accounts continue to use the existing sign-in methods. SSH access is controlled separately by the TrustSSH user mapping in DynamoDB.

## 1. Configure an external identity provider

### 1.1. Create an app client in the external Cognito user pool

In the AWS Console, open the existing Cognito user pool that you want to use as an identity provider. Create a dedicated confidential app client for TrustSSH with the following settings.

| Setting | Value |
|---|---|
| App client name | `trustssh-sso` |
| Client secret | Enabled |
| OAuth grant | Authorisation code grant |
| OAuth scopes | `openid`, `email`, `profile` |
| Allowed callback URL | `https://auth.trustssh.example.com/oauth2/idpresponse` |

Replace `auth.trustssh.example.com` with your deployed TrustSSH Cognito authentication domain. The external pool must also have a sign-in domain configured. Ensure the app client can read the user's email and email verification attributes.

Record the app client ID, client secret and OIDC issuer URL. For a Cognito pool using the standard issuer format, the URL is:

```text
https://cognito-idp.eu-west-2.amazonaws.com/eu-west-2_EXAMPLE
```

Replace the region and pool ID with those of the external user pool. Use the issuer published in its OIDC discovery metadata. For more information, see the [AWS OIDC identity provider documentation](https://docs.aws.amazon.com/cognito/latest/developerguide/cognito-user-pools-oidc-idp.html).

### 1.2. Configure TrustSSH Terraform

Add the following to your private `infra/terraform.tfvars` file:

```hcl
oidc_providers = {
  HomeLabSSO = {
    issuer_url    = "https://cognito-idp.eu-west-2.amazonaws.com/eu-west-2_EXAMPLE"
    client_id     = "your-client-id"
    client_secret = "your-client-secret"
  }
}
```

`HomeLabSSO` is the provider name that TrustSSH uses to identify this external identity provider. Additional providers can be added as separate entries in the map.

The provider configuration is marked as sensitive in Terraform. Keep `terraform.tfvars` private and protect access to Terraform state, which also contains the client secret.

To deploy TrustSSH with native accounts only, omit the variable or set it to an empty map:

```hcl
oidc_providers = {}
```

### 1.3. Deploy the configuration

Follow the [AWS Deployment Guide](aws-deployment.md) for AWS authentication and deployment prerequisites. From the `infra/` directory, run:

```bash
terraform validate
terraform plan
terraform apply
```

Terraform creates the OIDC identity provider in the TrustSSH user pool, maps the email attributes and enables the provider on the existing TrustSSH CLI app client.

### 1.4. Verify external authentication

Run:

```bash
trustssh account
```

Select the external identity provider in the TrustSSH managed login page and authenticate with an existing account. After the first successful sign-in, Cognito should create a federated profile in the TrustSSH user pool. Verify that the profile appears in the AWS Console and that its email matches the external account.

SSH certificate issuance requires a separate authorised SSH principal mapping.

## 2. Enrol a federated user

Ask the user to run `trustssh account` and sign in using the external provider at least once. The federated profile must exist in the TrustSSH Cognito pool before an administrator can grant access. If the profile is not immediately visible, allow time for Cognito's user listing to update.

In the AWS Lambda console, open `trustssh-users-add-federated` and invoke it with the following test event:

```json
{
  "identity_provider": "HomeLabSSO",
  "email": "user@example.com",
  "ssh_principals": ["ubuntu", "admin"],
  "max_duration_seconds": 14400
}
```

Use the provider name from `oidc_providers` and the user's actual email address. The user must be enabled and have a verified email. The maximum duration must be within the deployment's global certificate lifetime limit. If omitted, the deployment's default duration is used.

The function identifies the matching federated profile, obtains its TrustSSH Cognito subject ID and creates or updates its DynamoDB mapping. If invoked again for the same user, it replaces the assigned principals and duration, and enables access. Ambiguous or missing user matches are rejected.

A successful response contains `statusCode: 200` and the user's Cognito subject ID. The user can then run `trustssh login` to request a certificate.

## 3. Revoke federated SSH access

In the AWS Lambda console, open `trustssh-users-remove-federated` and invoke it with the following test event:

```json
{
  "identity_provider": "HomeLabSSO",
  "email": "user@example.com"
}
```

The function disables the user's SSH mapping while preserving the federated Cognito profile and the external account. The user can still authenticate, but subsequent certificate requests are refused once the mapping update is visible to the signer. Previously issued SSH certificates remain valid until their expiry. Repeated revocation is safe while the federated profile still exists.

To restore access, invoke `trustssh-users-add-federated` again with the intended principals and certificate duration.
