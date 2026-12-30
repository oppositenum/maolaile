"""Run interactively against the local console. No claims, gifts, or messages."""
import concurrent.futures
from datetime import datetime
from getpass import getpass, GetPassWarning
from http.cookiejar import CookieJar
from itertools import combinations
import os
import re
import sys
import warnings
import json
import urllib.request

PORT = int(os.environ.get("MAOLAILE_PORT", "8080"))
ROOT = f"http://127.0.0.1:{PORT}"
BASE = "/api/accounts"
ACTIONS = (
    "event-status", "boss-status", "scheduled-tasks",
    "account-info", "family-energy", "family-day-task", "today-animal",
    "piece-status", "search-rice-cake", "guild-status", "family-report",
    "check-online", "user-info", "update-user-data", "friend-boss-cannon",
    "mining-status", "beach-status", "mail-status", "enemy?isFriend=1",
    "mail-preview?kind=claim-mail&amount=1&type=2",
    "mail-preview?kind=claim-mail&amount=2&type=2&max_mails=1",
    "mail-preview?kind=claim-energy-mail&amount=1000&max_mails=1",
    "mail-preview?kind=make-rice-cake&amount=1&max_mails=1",
)


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class Console:
    def __init__(self):
        self.owner = None
        self.jar = CookieJar()

    def request(self, path, post=False, payload=None):
        client = urllib.request.build_opener(
            urllib.request.ProxyHandler({}), NoRedirect(),
            urllib.request.HTTPCookieProcessor(self.jar))
        headers = {}
        if path not in ("/api/login", "/api/session"):
            assert self.owner
            headers["X-Owner-ID"] = self.owner
        data = b"" if post else None
        if payload is not None:
            data = json.dumps(payload).encode()
            headers["Content-Type"] = "application/json"
        req = urllib.request.Request(ROOT + path, data=data, headers=headers)
        with client.open(req, timeout=90) as response:
            return json.load(response)

    def login(self):
        if not sys.stdin.isatty():
            raise RuntimeError("Run interactively from a local terminal")
        with warnings.catch_warnings():
            warnings.simplefilter("error", GetPassWarning)
            account = input("主账号：").strip()
            password = getpass("游戏密码（由本机管理台向游戏服验证）：")
        if not account or not password:
            raise ValueError("Account and password are required")
        try:
            info = self.request("/api/login", payload={"account": account, "password": password})
        finally:
            del password
        uid = str(info["owner"]["id"])
        assert uid.isascii() and uid.isdecimal() and int(uid) > 0
        self.owner = uid

    def check_session(self):
        assert str(self.request("/api/session")["owner"]["id"]) == self.owner

    def logout(self):
        try:
            if self.owner:
                result = self.request("/api/logout", post=True)
                assert result["status"] == "logged-out"
        finally:
            self.jar.clear()
            self.owner = None


def read(request, uid, action):
    if action not in ACTIONS:
        raise ValueError("Unknown read action")
    response = request(f"{BASE}/{uid}/actions/{action}", True)
    assert response["account_id"] == uid and response["action"] == action.split("?")[0]
    result = response["result"]
    assert result.get("id", uid) == uid
    if action == "scheduled-tasks":
        rows = result["jobs"]
        assert len({r["name"] for r in rows if not r["name"].startswith("boss-prize/")}) == 16
        assert all(r["enabled"] or not (r["running"] or r["next_run"]) for r in rows)
    if action == "event-status":
        for field, flag in (("richman_dice", "can_throw_dice"), ("beach_items_182", "can_shovel")):
            assert result[flag] is (None if result[field] is None else result[field] > 0)
    if action == "boss-status":
        for count, values in (("help_count", "help_bosses"), ("prize_count", "prize_ids")):
            if count in result:
                assert result[count] == len(result[values])
            else:
                assert result["unavailable"]
    if action.startswith("mail-preview?"):
        assert result["preview"] and result["max_mails"] == 1
        assert 0 <= result["planned"] <= 1
        if result["limited"]:
            assert result["planned"] == result["estimated_energy"] == 0
        if "kind=claim-mail" in action:
            expected = min(result["matched"], 2 if "amount=2" in action else 1)
            assert result["limited"] == (expected > 1)
            assert result["planned"] == (0 if expected > 1 else expected)
    return result


def check_queues(request, ids):
    windows = []
    for uid in ids:
        rows = [r for r in request(f"{BASE}/{uid}/logs")["logs"] if r["action"] != "auto-reconnect"][-(len(ACTIONS) + 3):]
        assert len(rows) == len(ACTIONS) + 3
        spans = []
        for row in rows:
            # RFC3339Nano from Go may have up to nine fractional digits.
            stamp = row["time"].replace("Z", "+00:00")
            stamp = re.sub(r"\.(\d+)", lambda m: "." + m[1][:6].ljust(6, "0"), stamp)
            start = datetime.fromisoformat(stamp).timestamp()
            spans.append((start, start + row["duration_ms"] / 1000))
        assert all(a[1] <= b[0] + 0.001 for a, b in zip(spans, spans[1:]))
        windows.append(spans)
    overlaps = sum(x < v and u < y for a, b in combinations(windows, 2)
                   for x, y in a for u, v in b)
    print("No same-account overlap. Concurrent cross-account pairs:", overlaps)


def verify(console):
    console.check_session()
    request = console.request
    accounts = request(BASE)["accounts"]
    ids = [a["id"] for a in accounts]
    assert ids and len(ids) == len(set(ids)) and console.owner in ids
    for row in accounts:
        uid = row["id"]
        assert uid.isascii() and uid.isdecimal() and int(uid) > 0
        detail = request(f"{BASE}/{uid}")
        assert detail["id"] == uid
        for item in (row, detail):
            assert not {"token", "zone_token", "zoneToken", "password"}.intersection(item)
            if "owner_id" in item:
                assert str(item["owner_id"]) == console.owner
    # A restored directory can contain many old accounts. Never turn a
    # routine verification into a bulk game request.
    small_directory = len(ids) <= 2
    if not small_directory:
        print("已核对本机账号目录，共", len(ids), "个账号。游戏服联检仅查询当前主号。")
        ids = [console.owner]
    before = {uid: read(request, uid, "mail-status") for uid in ids}
    with concurrent.futures.ThreadPoolExecutor(4) as pool:
        checks = {(uid, k): pool.submit(read, request, uid, k) for k in ACTIONS for uid in ids}
        for (uid, key), check in checks.items():
            if check.exception():
                print(uid[-3:], key, type(check.exception()).__name__)
        results = {key: task.result() for key, task in checks.items()}
    for uid in ids:
        mail = results[uid, "mail-status"]
        assert mail == before[uid] == read(request, uid, "mail-status"), "Inbox changed"
        assert results[uid, "family-energy"]["mail_energy"] == mail["mail_energy"]
        assert results[uid, "check-online"]["online"]
        assert results[uid, "boss-status"]["boss_cannon"] == results[uid, "family-energy"]["boss_cannon"]
        assert results[uid, "event-status"]["beach_items_182"] == results[uid, "user-info"]["beach_items_182"]
        plans = [results[uid, k]["planned"] for k in ACTIONS if k.startswith("mail-preview?")]
        print(uid[-3:], "inbox unchanged, planned", plans)
    if small_directory:
        batch = request("/api/batch/actions/check-online?scope=all", True)["results"]
        assert len(batch) == len(ids) and {row["id"] for row in batch} == set(ids)
        assert all(row["result"]["online"] and row["id"] == row["result"]["id"] for row in batch)
    check_queues(request, ids)
    console.check_session()
    print(len(results), "account checks passed, inbox unchanged")


def main():
    if not __debug__:
        raise RuntimeError("Enable Python assertions")
    console = Console()
    try:
        console.login()
        verify(console)
    finally:
        console.logout()


if __name__ == "__main__":
    main()
