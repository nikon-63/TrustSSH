import json
import logging
import os


logger = logging.getLogger(__name__)
_dynamodb = None


def handler(event, context):
    claims = event.get("requestContext", {}).get("authorizer", {}).get("jwt", {}).get("claims", {})
    cognito_sub = claims.get("sub")
    if not isinstance(cognito_sub, str) or not cognito_sub:
        return json_response(401, {"error": "unauthenticated", "message": "Authenticated Cognito subject was not found"})

    try:
        principals = load_principals(cognito_sub)
        return json_response(200, {"principals": principals})
    except Exception:
        logger.exception("Unable to retrieve SSH principals")
        return json_response(500, {"error": "internal_error", "message": "Unable to retrieve SSH principals"})


def load_principals(cognito_sub):
    table = dynamodb().Table(os.environ["USER_MAPPING_TABLE"])
    response = table.get_item(
        Key={"cognito_sub": cognito_sub},
        ConsistentRead=True,
        ProjectionExpression="#enabled, #principals",
        ExpressionAttributeNames={"#enabled": "enabled", "#principals": "ssh_principals"},
    )
    mapping = response.get("Item") or {}
    if mapping.get("enabled") is not True:
        return []

    principals = mapping.get("ssh_principals") or []
    if not isinstance(principals, (list, set)) or any(
        not isinstance(principal, str) or not principal.strip() for principal in principals
    ):
        raise ValueError("Invalid SSH principals in user mapping")
    if isinstance(principals, set):
        return sorted(principals)
    return principals


def dynamodb():
    global _dynamodb
    if _dynamodb is None:
        import boto3

        _dynamodb = boto3.resource("dynamodb")
    return _dynamodb


def json_response(status_code, body):
    return {
        "statusCode": status_code,
        "headers": {"content-type": "application/json", "cache-control": "no-store"},
        "body": json.dumps(body),
    }
