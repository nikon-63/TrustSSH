import logging
from datetime import datetime, timezone

from botocore.exceptions import ClientError

from federated_common import RequestError, find_user, mapping_table, parse_request, response


logger = logging.getLogger(__name__)


def handler(event, context):
    try:
        body = parse_request(event)
        provider = body["identity_provider"]
        email = body["email"]
        sub = find_user(provider, email)
        try:
            mapping_table().update_item(
                Key={"cognito_sub": sub},
                UpdateExpression="SET #enabled = :disabled, #updated = :now",
                ConditionExpression="attribute_exists(#sub)",
                ExpressionAttributeNames={"#enabled": "enabled", "#updated": "updated_at", "#sub": "cognito_sub"},
                ExpressionAttributeValues={
                    ":disabled": False,
                    ":now": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
                },
            )
        except ClientError as exc:
            if exc.response["Error"]["Code"] != "ConditionalCheckFailedException":
                raise
        return response(200, {"message": "Federated SSH access revoked", "cognito_sub": sub, "email": email, "identity_provider": provider})
    except RequestError as exc:
        return response(exc.status, {"error": str(exc)})
    except Exception:
        logger.exception("Unable to revoke federated SSH access")
        return response(500, {"error": "Internal server error"})
