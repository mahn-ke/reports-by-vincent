"""Tests for the sidecar's login handling with a fake garminconnect (no network, synthetic data).
Run: python -m unittest garmin/test_main.py (needs flask)."""
import os
import sys
import tempfile
import types
import unittest

calls = {"password_logins": 0}


class FakeAuthError(Exception):
    pass


FakeAuthError.__name__ = "GarminConnectAuthenticationError"


class FakeGarth:
    def dump(self, path):
        os.makedirs(path, exist_ok=True)
        open(os.path.join(path, "oauth1_token.json"), "w").write("{}")


class FakeGarmin:
    mode = "ok"  # ok | mfa | bad

    def __init__(self, email=None, password=None, return_on_mfa=False):
        self.email, self.password, self.client = email, password, FakeGarth()

    def login(self, tokenstore=None):
        if tokenstore is not None:
            if not os.path.exists(os.path.join(tokenstore, "oauth1_token.json")):
                raise FileNotFoundError(tokenstore)
            return None
        calls["password_logins"] += 1
        if FakeGarmin.mode == "bad" or self.password == "wrong":
            raise FakeAuthError("401 Unauthorized")
        if FakeGarmin.mode == "mfa":
            return ("needs_mfa", {"state": 1})
        return None

    def resume_login(self, state, code):
        if code != "123456":
            raise FakeAuthError("401 invalid MFA code")

    def get_body_composition(self, start, end):
        return {"dateWeightList": [{"weight": 80500, "bodyFat": 18.2, "calendarDate": end}]}


sys.modules["garminconnect"] = types.SimpleNamespace(Garmin=FakeGarmin)
os.environ.update(GARMIN_EMAIL="user@example.test", GARMIN_PASSWORD="pw",
                  GARMIN_TOKENSTORE=os.path.join(tempfile.mkdtemp(), "tokens"))
sys.path.insert(0, os.path.dirname(__file__))
import main  # noqa: E402


class SidecarTest(unittest.TestCase):
    def setUp(self):
        main._api, main._blocked = None, None
        main._pending.clear()
        calls["password_logins"] = 0
        FakeGarmin.mode = "ok"
        store = main.TOKENSTORE
        if os.path.exists(store):
            for f in os.listdir(store):
                os.remove(os.path.join(store, f))
        self.c = main.app.test_client()

    def test_fetch_logs_in_once_then_reuses_tokens(self):
        self.assertEqual(self.c.get("/fetch?days=14").status_code, 200)
        main._api = None  # simulate a restart: tokens must come from the store
        r = self.c.get("/fetch?days=14")
        self.assertEqual(r.status_code, 200)
        self.assertEqual(r.get_json()[0]["weight"], 80.5)
        self.assertEqual(calls["password_logins"], 1)

    def test_mfa_blocks_background_logins_until_user_finishes(self):
        FakeGarmin.mode = "mfa"
        r = self.c.get("/fetch")
        self.assertEqual((r.status_code, r.get_json()["code"]), (428, "mfa_required"))
        self.c.get("/fetch")
        self.assertEqual(calls["password_logins"], 1, "hourly polls must not trigger new MFA mails")

        r = self.c.post("/login", json={})
        self.assertEqual(r.status_code, 428)
        nonce = r.get_json()["nonce"]
        self.assertEqual(self.c.post("/login", json={"nonce": nonce, "mfa_code": "000000"}).status_code, 401)
        r = self.c.post("/login", json={})
        nonce = r.get_json()["nonce"]
        self.assertEqual(self.c.post("/login", json={"nonce": nonce, "mfa_code": "123456"}).status_code, 200)
        self.assertEqual(self.c.get("/fetch").status_code, 200)

    def test_bad_credentials_block_and_password_override(self):
        FakeGarmin.mode = "bad"
        self.assertEqual(self.c.get("/fetch").status_code, 401)
        self.c.get("/fetch")
        self.assertEqual(calls["password_logins"], 1, "a rejected password must not be retried every hour")
        FakeGarmin.mode = "ok"
        self.assertEqual(self.c.post("/login", json={"password": "new"}).status_code, 200)
        self.assertEqual(self.c.get("/fetch").status_code, 200)


if __name__ == "__main__":
    unittest.main()
