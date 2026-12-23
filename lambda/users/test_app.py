import importlib.util
import json
import logging
import os
from pathlib import Path
import unittest
from unittest.mock import MagicMock, patch

from botocore.exceptions import ClientError


def load_handler(name):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).parent / name / "app.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module.handler


add_user = load_handler("add-federated")
remove_user = load_handler("remove-federated")


def profile(sub="subject-1", provider="HomeLabSSO", email="user@example.com", verified=True, enabled=True, status="EXTERNAL_PROVIDER"):
    return {
        "UserStatus": status,
        "Enabled": enabled,
        "UserAttributes": [
            {"Name": "sub", "Value": sub},
            {"Name": "email", "Value": email},
            {"Name": "email_verified", "Value": str(verified).lower()},
            {"Name": "identities", "Value": json.dumps([{"providerName": provider, "providerType": "OIDC", "userId": "external-id"}])},
        ],
    }


class FederatedUsersTests(unittest.TestCase):
    def setUp(self):
        self.environment = patch.dict(os.environ, {
            "USER_POOL_ID": "pool-id",
            "USER_MAPPING_TABLE": "mapping-table",
            "DEFAULT_DURATION_SECONDS": "1800",
            "MAX_DURATION_SECONDS": "14400",
        })
        self.environment.start()
        self.addCleanup(self.environment.stop)
        self.addCleanup(logging.disable, logging.NOTSET)
        logging.disable(logging.CRITICAL)
        self.cognito = MagicMock()
        self.cognito.exceptions.UserNotFoundException = type("UserNotFoundException", (Exception,), {})
        self.table = MagicMock()
        self.client_patch = patch("federated_common.boto3.client", return_value=self.cognito)
        self.resource_patch = patch("federated_common.boto3.resource")
        self.client_patch.start()
        self.resource_patch.start().return_value.Table.return_value = self.table
        self.addCleanup(self.client_patch.stop)
        self.addCleanup(self.resource_patch.stop)
        self.pages = self.cognito.get_paginator.return_value.paginate
        self.pages.return_value = [{"Users": [{"Username": "HomeLabSSO_external-id"}]}]
        self.cognito.admin_get_user.return_value = profile()
        self.identity = {"identity_provider": "HomeLabSSO", "email": "user@example.com"}
        self.grant = {**self.identity, "ssh_principals": ["ubuntu", "admin"], "max_duration_seconds": 14400}

    def test_grant(self):
        result = add_user(self.grant, None)
        self.assertEqual(result["statusCode"], 200)
        self.assertEqual(json.loads(result["body"])["cognito_sub"], "subject-1")
        self.pages.assert_called_once_with(UserPoolId="pool-id", Filter='email = "user@example.com"')
        kwargs = self.table.update_item.call_args.kwargs
        self.assertEqual(kwargs["Key"], {"cognito_sub": "subject-1"})
        self.assertEqual(kwargs["ExpressionAttributeValues"][":principals"], ["ubuntu", "admin"])
        self.assertEqual(kwargs["ExpressionAttributeValues"][":duration"], 14400)
        self.assertTrue(kwargs["ExpressionAttributeValues"][":enabled"])
        self.assertIn("if_not_exists", kwargs["UpdateExpression"])

    def test_default_duration_and_duplicate_principals(self):
        result = add_user({**self.identity, "ssh_principals": ["ubuntu", "ubuntu"]}, None)
        self.assertEqual(result["statusCode"], 200)
        values = self.table.update_item.call_args.kwargs["ExpressionAttributeValues"]
        self.assertEqual(values[":duration"], 1800)
        self.assertEqual(values[":principals"], ["ubuntu"])

    def test_revoke(self):
        result = remove_user(self.identity, None)
        self.assertEqual(result["statusCode"], 200)
        kwargs = self.table.update_item.call_args.kwargs
        self.assertEqual(kwargs["Key"], {"cognito_sub": "subject-1"})
        self.assertFalse(kwargs["ExpressionAttributeValues"][":disabled"])
        self.assertEqual(kwargs["ConditionExpression"], "attribute_exists(#sub)")
        self.cognito.admin_delete_user.assert_not_called()

    def test_revoke_missing_mapping_is_idempotent(self):
        self.table.update_item.side_effect = ClientError({"Error": {"Code": "ConditionalCheckFailedException"}}, "UpdateItem")
        self.assertEqual(remove_user(self.identity, None)["statusCode"], 200)

    def test_same_email_other_provider_and_native_account(self):
        self.pages.return_value = [{"Users": [{"Username": "native"}, {"Username": "other"}]}, {"Users": [{"Username": "target"}]}]
        self.cognito.admin_get_user.side_effect = [profile(status="CONFIRMED"), profile(provider="OtherSSO"), profile()]
        self.assertEqual(add_user(self.grant, None)["statusCode"], 200)
        self.assertEqual(self.table.update_item.call_args.kwargs["Key"], {"cognito_sub": "subject-1"})

    def test_ambiguous_users(self):
        self.pages.return_value = [{"Users": [{"Username": "one"}]}, {"Users": [{"Username": "two"}]}]
        self.cognito.admin_get_user.side_effect = [profile(), profile(sub="subject-2"), profile(), profile(sub="subject-2")]
        self.assertEqual(add_user(self.grant, None)["statusCode"], 409)
        self.assertEqual(remove_user(self.identity, None)["statusCode"], 409)
        self.table.update_item.assert_not_called()

    def test_missing_or_mismatched_user(self):
        for value in [profile(provider="OtherSSO"), profile(email="other@example.com"), profile(status="CONFIRMED")]:
            with self.subTest(profile=value):
                self.cognito.admin_get_user.return_value = value
                self.assertEqual(add_user(self.grant, None)["statusCode"], 404)
                self.assertEqual(remove_user(self.identity, None)["statusCode"], 404)
        self.table.update_item.assert_not_called()

    def test_unverified_or_disabled_users_cannot_be_granted_but_can_be_revoked(self):
        for value in [profile(verified=False), profile(enabled=False)]:
            with self.subTest(profile=value):
                self.cognito.admin_get_user.return_value = value
                self.assertEqual(add_user(self.grant, None)["statusCode"], 400)
                self.assertEqual(remove_user(self.identity, None)["statusCode"], 200)

    def test_invalid_request(self):
        for event in [{}, {"body": "{"}, {"body": "[]"}, {**self.grant, "email": " "}, {**self.grant, "identity_provider": 1}]:
            with self.subTest(event=event):
                self.assertEqual(add_user(event, None)["statusCode"], 400)
                self.assertEqual(remove_user(event, None)["statusCode"], 400)
        self.table.update_item.assert_not_called()

    def test_invalid_principals_and_duration(self):
        for key, value in [("ssh_principals", []), ("ssh_principals", "ubuntu"), ("ssh_principals", ["a,b"]), ("ssh_principals", ["a b"]), ("ssh_principals", [1]), ("max_duration_seconds", 0), ("max_duration_seconds", 14401), ("max_duration_seconds", True), ("max_duration_seconds", "1800")]:
            with self.subTest(key=key, value=value):
                self.assertEqual(add_user({**self.grant, key: value}, None)["statusCode"], 400)
        self.table.update_item.assert_not_called()

    def test_service_failure(self):
        self.table.update_item.side_effect = ClientError({"Error": {"Code": "AccessDeniedException"}}, "UpdateItem")
        for handler, event in [(add_user, self.grant), (remove_user, self.identity)]:
            result = handler(event, None)
            self.assertEqual(result["statusCode"], 500)
            self.assertEqual(json.loads(result["body"]), {"error": "Internal server error"})


if __name__ == "__main__":
    unittest.main()
