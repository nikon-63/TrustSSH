import json
import os
import unittest
from unittest.mock import patch

import app


class PrincipalsLookupTests(unittest.TestCase):
    def setUp(self):
        self.enterContext(patch.dict(os.environ, {"USER_MAPPING_TABLE": "trustssh-user-mappings"}))
        self.dynamodb = self.enterContext(patch.object(app, "dynamodb"))
        self.logger = self.enterContext(patch.object(app, "logger"))
        self.table = self.dynamodb.return_value.Table.return_value
        self.event = {
            "version": "2.0",
            "routeKey": "GET /me/principals",
            "requestContext": {"authorizer": {"jwt": {"claims": {"sub": "signed-in-user"}}}},
            "queryStringParameters": {"cognito_sub": "another-user"},
            "body": json.dumps({"cognito_sub": "another-user"}),
        }

    def test_returns_only_principals_for_authenticated_subject(self):
        self.table.get_item.return_value = {
            "Item": {"enabled": True, "ssh_principals": ["ubuntu", "developer"]}
        }

        response = app.handler(self.event, None)

        self.assertEqual(response["statusCode"], 200)
        self.assertEqual(json.loads(response["body"]), {"principals": ["ubuntu", "developer"]})
        self.assertEqual(response["headers"]["cache-control"], "no-store")
        self.dynamodb.return_value.Table.assert_called_once_with("trustssh-user-mappings")
        self.table.get_item.assert_called_once_with(
            Key={"cognito_sub": "signed-in-user"},
            ConsistentRead=True,
            ProjectionExpression="#enabled, #principals",
            ExpressionAttributeNames={"#enabled": "enabled", "#principals": "ssh_principals"},
        )
        self.table.put_item.assert_not_called()
        self.table.update_item.assert_not_called()
        self.table.delete_item.assert_not_called()

    def test_missing_disabled_or_empty_mapping_returns_empty_list(self):
        for mapping in (
            {},
            {"Item": {"enabled": False, "ssh_principals": ["admin"]}},
            {"Item": {"enabled": True, "ssh_principals": []}},
        ):
            with self.subTest(mapping=mapping):
                self.table.get_item.return_value = mapping
                response = app.handler(self.event, None)
                self.assertEqual(response["statusCode"], 200)
                self.assertEqual(json.loads(response["body"]), {"principals": []})

    def test_requires_authenticated_subject(self):
        self.event["requestContext"]["authorizer"]["jwt"]["claims"] = {}
        response = app.handler(self.event, None)
        self.assertEqual(response["statusCode"], 401)
        self.dynamodb.assert_not_called()

    def test_database_error_returns_generic_error(self):
        self.table.get_item.side_effect = RuntimeError("private database information")
        response = app.handler(self.event, None)
        self.assertEqual(response["statusCode"], 500)
        self.assertEqual(json.loads(response["body"]), {
            "error": "internal_error",
            "message": "Unable to retrieve SSH principals",
        })

    def test_malformed_principals_fail_closed(self):
        self.table.get_item.return_value = {"Item": {"enabled": True, "ssh_principals": "admin"}}
        response = app.handler(self.event, None)
        self.assertEqual(response["statusCode"], 500)

    def test_string_sets_are_returned_as_arrays(self):
        self.table.get_item.return_value = {
            "Item": {"enabled": True, "ssh_principals": {"ubuntu", "developer"}}
        }
        response = app.handler(self.event, None)
        self.assertEqual(json.loads(response["body"]), {"principals": ["developer", "ubuntu"]})


if __name__ == "__main__":
    unittest.main()
