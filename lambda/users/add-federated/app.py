import logging
import os
from datetime import datetime, timezone

from federated_common import RequestError, find_user, mapping_table, parse_request, response


logger = logging.getLogger(__name__)


def handler(event, context):
    try:
        body = parse_request(event)
        principals = body.get("ssh_principals")
        if not isinstance(principals, list) or not principals or any(
            not isinstance(p, str) or not p or any(c.isspace() or c == "," or ord(c) < 32 or ord(c) == 127 for c in p)
            for p in principals
        ):
            raise RequestError(400, "ssh_principals must be a non-empty list of valid principal names")

        duration = body.get("max_duration_seconds", int(os.environ["DEFAULT_DURATION_SECONDS"]))
        if type(duration) is not int or not 0 < duration <= int(os.environ["MAX_DURATION_SECONDS"]):
            raise RequestError(400, "max_duration_seconds must be a positive integer within the global limit")

        provider = body["identity_provider"]
        email = body["email"]
        sub = find_user(provider, email, require_verified=True)
        now = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
        mapping_table().update_item(
            Key={"cognito_sub": sub},
            UpdateExpression=(
                "SET #email = :email, #provider = :provider, #enabled = :enabled, "
                "#principals = :principals, #duration = :duration, "
                "#created = if_not_exists(#created, :now), #updated = :now"
            ),
            ExpressionAttributeNames={
                "#email": "email",
                "#provider": "identity_provider",
                "#enabled": "enabled",
                "#principals": "ssh_principals",
                "#duration": "max_duration_seconds",
                "#created": "created_at",
                "#updated": "updated_at",
            },
            ExpressionAttributeValues={
                ":email": email,
                ":provider": provider,
                ":enabled": True,
                ":principals": list(dict.fromkeys(principals)),
                ":duration": duration,
                ":now": now,
            },
        )
        return response(200, {"message": "Federated SSH access granted", "cognito_sub": sub, "email": email, "identity_provider": provider})
    except RequestError as exc:
        return response(exc.status, {"error": str(exc)})
    except Exception:
        logger.exception("Unable to grant federated SSH access")
        return response(500, {"error": "Internal server error"})
