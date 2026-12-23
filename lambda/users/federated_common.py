import json
import os

import boto3


class RequestError(Exception):
    def __init__(self, status, message):
        super().__init__(message)
        self.status = status


def response(status, body):
    return {"statusCode": status, "body": json.dumps(body)}


def parse_request(event):
    try:
        body = json.loads(event["body"]) if isinstance(event.get("body"), str) else event
    except (AttributeError, ValueError):
        raise RequestError(400, "Invalid request body")
    if not isinstance(body, dict):
        raise RequestError(400, "Invalid request body")
    for field in ("identity_provider", "email"):
        value = body.get(field)
        if not isinstance(value, str) or not value.strip() or value != value.strip():
            raise RequestError(400, f"{field} is required")
    return body


def find_user(provider, email, require_verified=False):
    client = boto3.client("cognito-idp")
    pool_id = os.environ["USER_POOL_ID"]
    paginator = client.get_paginator("list_users")
    matches = {}
    for page in paginator.paginate(UserPoolId=pool_id, Filter=f"email = {json.dumps(email, ensure_ascii=False)}"):
        for user in page.get("Users", []):
            try:
                profile = client.admin_get_user(UserPoolId=pool_id, Username=user["Username"])
            except client.exceptions.UserNotFoundException:
                continue
            attributes = {attr["Name"]: attr["Value"] for attr in profile["UserAttributes"]}
            if profile.get("UserStatus") != "EXTERNAL_PROVIDER" or attributes.get("email") != email:
                continue
            identities = json.loads(attributes.get("identities", "[]"))
            if not any(identity.get("providerName") == provider and identity.get("providerType") == "OIDC" for identity in identities):
                continue
            sub = attributes["sub"]
            matches[sub] = (profile, attributes)

    if not matches:
        raise RequestError(404, "Federated user not found. The user must sign in to TrustSSH first.")
    if len(matches) != 1:
        raise RequestError(409, "Multiple federated users match this provider and email")

    sub, (profile, attributes) = next(iter(matches.items()))
    if require_verified and (not profile.get("Enabled") or attributes.get("email_verified") != "true"):
        raise RequestError(400, "Federated user must be enabled and have a verified email")
    return sub


def mapping_table():
    return boto3.resource("dynamodb").Table(os.environ["USER_MAPPING_TABLE"])
