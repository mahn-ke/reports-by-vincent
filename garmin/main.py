"""Garmin Connect sidecar: body composition for reports.

Logs in once and keeps the garth tokens in GARMIN_TOKENSTORE (a volume), so the hourly poll
reuses them instead of logging in with the password. When Garmin needs the user (MFA code,
changed password) it answers with a structured error, and the background poll stops trying
password logins (which would send an MFA mail every hour or lock the account) until the user
logs in through POST /login, proxied from reports' /fix/garmin page. Passwords are never stored.
"""
import logging
import os
import secrets
import threading
import time
from datetime import datetime, timedelta

from flask import Flask, jsonify, request

app = Flask(__name__)
logging.basicConfig(level=logging.INFO)
log = logging.getLogger(__name__)

GARMIN_EMAIL = os.environ.get("GARMIN_EMAIL", "")
GARMIN_PASSWORD = os.environ.get("GARMIN_PASSWORD", "")
TOKENSTORE = os.environ.get("GARMIN_TOKENSTORE", "/data/garmin-tokens")
PENDING_TTL = 600  # seconds an MFA challenge stays valid

_lock = threading.Lock()
_api = None          # logged-in client
_blocked = None      # (status, code, message) while the user has to act
_pending = {}        # nonce -> (client, client_state, created)


class LoginNeeded(Exception):
    def __init__(self, status, code, message):
        super().__init__(message)
        self.status, self.code, self.message = status, code, message


def classify(e):
    """Maps a garminconnect/garth exception to (HTTP status, code)."""
    name, msg = type(e).__name__, str(e).lower()
    if "toomanyrequests" in name.lower() or "429" in msg:
        return 429, "rate_limited"
    if "mfa" in msg:
        return 428, "mfa_required"
    if "authentication" in name.lower() or "401" in msg or "403" in msg:
        return 401, "bad_credentials"
    return 500, "error"


def _save(api):
    os.makedirs(TOKENSTORE, exist_ok=True)
    api.garth.dump(TOKENSTORE)


def _password_login(email, password):
    """Returns a logged-in client, or raises LoginNeeded (with an MFA nonce when Garmin asks)."""
    import garminconnect

    api = garminconnect.Garmin(email, password, return_on_mfa=True)
    result = api.login()
    if isinstance(result, tuple) and result and result[0] == "needs_mfa":
        nonce = secrets.token_urlsafe(16)
        _pending[nonce] = (api, result[1], time.time())
        err = LoginNeeded(428, "mfa_required", "Garmin sent a one-time code")
        err.nonce = nonce
        raise err
    _save(api)
    return api


def client():
    """The cached client, else tokens from the store, else one password login (if not blocked)."""
    global _api, _blocked
    if _api is not None:
        return _api
    import garminconnect

    try:
        api = garminconnect.Garmin()
        api.login(TOKENSTORE)
        _api = api
        return api
    except Exception as e:  # missing or expired tokens
        log.info("No usable stored Garmin login (%s)", type(e).__name__)

    if _blocked:
        raise LoginNeeded(*_blocked)
    if not GARMIN_EMAIL or not GARMIN_PASSWORD:
        raise LoginNeeded(503, "not_configured", "GARMIN_EMAIL/GARMIN_PASSWORD not configured")
    try:
        _api = _password_login(GARMIN_EMAIL, GARMIN_PASSWORD)
        return _api
    except LoginNeeded as e:
        _blocked = (e.status, e.code, e.message)
        raise
    except Exception as e:
        status, code = classify(e)
        if code in ("bad_credentials", "mfa_required"):
            _blocked = (status, code, str(e))
        raise LoginNeeded(status, code, str(e))


@app.get("/fetch")
def fetch():
    global _api
    days = request.args.get("days", type=int) or 365 * 5
    end = datetime.now()
    start = end - timedelta(days=days)
    with _lock:
        try:
            api = client()
            try:
                result = api.get_body_composition(start.strftime("%Y-%m-%d"), end.strftime("%Y-%m-%d"))
            except Exception as e:
                if classify(e)[1] != "bad_credentials":
                    raise
                _api = None  # token rejected: retry once with a fresh login
                result = client().get_body_composition(start.strftime("%Y-%m-%d"), end.strftime("%Y-%m-%d"))
        except LoginNeeded as e:
            log.warning("Garmin needs the user: %s", e.code)
            return jsonify({"error": e.message, "code": e.code}), e.status
        except Exception as e:
            status, code = classify(e)
            log.error("Garmin fetch failed: %s", e)
            return jsonify({"error": str(e), "code": code}), status

    entries = []
    for item in result.get("dateWeightList", []):
        weight_raw = item.get("weight") or 0
        smm_raw = item.get("skeletalMuscleMass") or 0
        bone_raw = item.get("boneMass") or 0

        # Garmin returns weight/mass in grams when > 1000, convert to kg.
        weight = weight_raw / 1000.0 if weight_raw > 1000 else float(weight_raw)
        smm = smm_raw / 1000.0 if smm_raw > 1000 else float(smm_raw)
        bone = bone_raw / 1000.0 if bone_raw > 1000 else float(bone_raw)

        sampled_at = item.get("sampledAt") or item.get("calendarDate")
        if not sampled_at:
            continue

        entries.append({
            "measured_at": sampled_at,
            "weight": round(weight, 1),
            "bmi": float(item.get("bmi") or 0),
            "body_fat": float(item.get("bodyFat") or 0),
            "skeletal_muscle_mass": round(smm, 1),
            "bone_mass": round(bone, 1),
            "body_water": float(item.get("bodyWater") or 0),
        })

    log.info("Returning %d body measurements", len(entries))
    return jsonify(entries)


@app.post("/login")
def login():
    """Two steps: {password?} starts a login (password defaults to GARMIN_PASSWORD); when Garmin
    asks for MFA the answer is 428 with a nonce, and {nonce, mfa_code} finishes it."""
    global _api, _blocked
    body = request.get_json(silent=True) or {}
    with _lock:
        now = time.time()
        for n in [n for n, p in _pending.items() if now - p[2] > PENDING_TTL]:
            del _pending[n]
        try:
            if body.get("mfa_code"):
                pending = _pending.pop(body.get("nonce", ""), None)
                if not pending:
                    return jsonify({"error": "The code request expired — start again.", "code": "expired"}), 410
                api, state, _ = pending
                try:
                    api.resume_login(state, str(body["mfa_code"]).strip())
                except Exception as e:
                    status, code = classify(e)
                    if status != 429:
                        status, code = 401, "invalid_code"
                    log.warning("Garmin MFA code rejected: %s", code)
                    return jsonify({"error": "Garmin rejected the code — start again for a new one.", "code": code}), status
                _save(api)
            else:
                password = body.get("password") or GARMIN_PASSWORD
                if not GARMIN_EMAIL or not password:
                    return jsonify({"error": "GARMIN_EMAIL is not configured", "code": "not_configured"}), 503
                api = _password_login(GARMIN_EMAIL, password)
        except LoginNeeded as e:
            out = {"error": e.message, "code": e.code}
            if getattr(e, "nonce", None):
                out["nonce"] = e.nonce
            return jsonify(out), e.status
        except Exception as e:
            status, code = classify(e)
            log.warning("Garmin login failed: %s", code)
            return jsonify({"error": str(e), "code": code}), status
        _api, _blocked = api, None
    log.info("Garmin login stored")
    return jsonify({"ok": True})


@app.get("/status")
def status():
    return jsonify({"logged_in": _api is not None, "blocked": _blocked[1] if _blocked else None})


if __name__ == "__main__":
    app.run(host="0.0.0.0", port=8080, threaded=True)
