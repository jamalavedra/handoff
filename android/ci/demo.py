#!/usr/bin/env python3
"""A Handoff server with a workspace worth looking at, for the app's tests and store screenshots.

usage: demo.py <handoff binary> <empty database's URL> <file to write the sign-ins to>

Runs until stopped. A stand-in model on the next port answers for the workspace's agent, so no key is
needed. The emulator reaches this machine at 10.0.2.2, which is why the server calls itself that.
"""
import datetime
import json
import os
import struct
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
import zlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(os.environ.get("DEMO_PORT", "8092"))
BASE = f"http://127.0.0.1:{PORT}"
QUESTION = "Northfold is cheaper. Greenleaf delivers in 3 days. Which one should I order from?"


def call(name, args):
    return {"content": None, "tool_calls": [{"id": f"c{time.time_ns()}", "type": "function", "function": {"name": name, "arguments": json.dumps(args)}}]}


def answer(messages, tools):
    system, last = str(messages[0]["content"]), messages[-1]
    names = {t["function"]["name"] for t in tools}
    said = " ".join(str(m["content"]) for m in messages if m["role"] == "user")
    if system.startswith("You triage"):
        return {"content": "{}"}
    if last["role"] == "tool":
        if "bag supplier" in said:
            return {"content": QUESTION}
        return {"content": "You have **two** things due today and one overdue. Start with the invoices."}
    if "bag supplier" in said and "Greenleaf it is" not in said and "ask_person" in names and "Greenleaf" not in str(last["content"])[-200:]:
        return call("ask_person", {"question": QUESTION, "options": ["Northfold", "Greenleaf"]})
    if "search_tasks" in names and "overdue" in said:
        return call("search_tasks", {"assignee": "me"})
    return {"content": "Done. I'll keep an eye on it."}


class Model(BaseHTTPRequestHandler):
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        out = json.dumps({"choices": [{"message": answer(body["messages"], body.get("tools") or [])}], "usage": {"total_tokens": 100}}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(out)))
        self.end_headers()
        self.wfile.write(out)

    def log_message(self, *_):
        pass


class Stay(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *_):
        return None  # the cookie is on the redirect itself


opener = urllib.request.build_opener(Stay)


def request(path, data=None, cookie=None, kind="application/json"):
    headers = {"X-Handoff": "1", "Content-Type": kind}
    if cookie:
        headers["Cookie"] = f"handoff_session={cookie}"
    req = urllib.request.Request(BASE + path, data, headers)
    try:
        return opener.open(req, timeout=60)
    except urllib.error.HTTPError as e:
        if e.code < 400:
            return e
        raise SystemExit(f"{path}: {e.code} {e.read().decode()}") from None


def sign_in(email):
    link = json.load(request("/api/login", json.dumps({"email": email}).encode()))["dev_link"]
    token = urllib.parse.parse_qs(urllib.parse.urlparse(link).query)["token"][0]
    r = request("/auth/verify", urllib.parse.urlencode({"token": token}).encode(), kind="application/x-www-form-urlencoded")
    return r.headers["Set-Cookie"].split("handoff_session=")[1].split(";")[0]


def tool(cookie, tool_name, /, **args):
    return json.load(request(f"/api/tools/{tool_name}", json.dumps(args).encode(), cookie))


def picture(w=640, h=360):
    """A small gradient, as PNG, so nothing binary has to live in the repository."""
    rows = b"".join(b"\0" + b"".join(bytes((40 + x * 120 // w, 90 + y * 100 // h, 170)) for x in range(w)) for y in range(h))
    chunk = lambda t, d: struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d))
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(rows)) + chunk(b"IEND", b"")


def seed():
    day = lambda n: str(datetime.date.today() + datetime.timedelta(days=n))
    maya = sign_in("maya@acme.test")
    t = lambda tool_name, /, **a: tool(maya, tool_name, **a)
    t("clear_examples")
    t("invite", email="bo@acme.test", name="Bo Lindqvist")
    bo = sign_in("bo@acme.test")
    t("create_agent", name="Acme Agent")
    t("set_triage", agent="Acme Agent", base_url=f"http://127.0.0.1:{PORT + 100}/v1", model="stand-in", credential="x")
    launch = t("create_project", name="Spring launch", emoji="🚀", visibility="company")
    launch = launch.get("project", launch)["id"]
    t("create_property", project=launch, name="Stage", type="select", options=["Idea", "Doing", "Shipped"])
    t("create_property", project=launch, name="Lead", type="person")
    t("create_property", project=launch, name="Budget", type="number")
    tasks = t("create_tasks", tasks=[
        {"title": "Pay the print shop's invoices", "due": day(-2), "priority": 1, "assignee": "me", "body": "Both are in the shared inbox.\nAsk for **30 days** next time."},
        {"title": "Send the launch note to partners", "due": day(0), "assignee": "me", "project": launch, "props": {"Stage": "Doing", "Lead": "bo@acme.test", "Budget": 1200}, "todos": ["Draft the note", "Check the partner list", "Send it by 5pm"]},
        {"title": "Find a compostable bag supplier", "due": day(0), "assignee": "me", "project": launch, "props": {"Stage": "Doing"}},
        {"title": "Book the photographer", "due": day(3), "assignee": "me", "project": launch, "props": {"Stage": "Idea"}},
        {"title": "New shelf labels", "assignee": "bo@acme.test", "project": launch, "props": {"Stage": "Shipped"}},
        {"title": "Water the office plants", "due": day(5), "assignee": "me", "repeat": "weekly"},
        {"title": "Write the weekly summary", "due": day(4), "assignee": "Acme Agent", "repeat": "weekly", "run_at": "09:00", "project": launch},
    ])["tasks"]
    note, bags, photo = tasks[1]["id"], tasks[2]["id"], tasks[3]["id"]
    first = tool(maya, "get_task", id=note)["task"]["todos"][0]["id"]
    t("update_todo", id=first, done=True, result="Two short paragraphs")
    t("link_tasks", blocker=note, blocked=photo, type="related")
    t("save_view", project=launch, name="By stage", shared=True, config={"layout": "board", "group_by": next(
        p["id"] for x in t("list_projects")["projects"] if x["id"] == launch for p in x["properties"] if p["name"] == "Stage"),
        "sort": "manual", "filter": {"status": [], "priority": [], "due": [], "props": {}}, "visible": None, "columns": [], "show_done": True})
    t("create_note", project=launch, title="What we know about the launch", body="# Goal\n\nBe in **40 shops** by April.\n\n- Labels are recyclable\n- [x] Prices agreed\n- [ ] Photos\n\n| Week | What |\n|---|---|\n| 1 | Samples |\n| 2 | Photos |\n\n> Keep the tone plain.")
    up = json.load(request(f"/api/uploads?task={note}&name=shelf.png", picture(), maya, "application/octet-stream"))
    me = json.load(request("/api/me", cookie=maya))["member"]["name"]
    tool(bo, "comment", id=note, body=f"Looks good. @{me} can you add the delivery dates?")
    c = tool(maya, "get_task", id=note)["comments"][-1]["id"]
    t("react", comment=c, emoji="👍")
    t("comment", id=note, body=f"Added. Here's the shelf:\n\n![shelf.png](/api/files/{up['id']})", reply_to=c)
    t("comment", id=bags, body="@Acme Agent find us a compostable bag supplier")
    t("share_task", task=note, email="guest@partner.test")
    for _ in range(60):
        if tool(maya, "get_task", id=bags)["task"].get("waiting_on"):
            break
        time.sleep(0.5)
    else:
        raise SystemExit("the agent never asked its question")
    return {"host": f"http://10.0.2.2:{PORT}", "session": maya, "note_task": note, "question_task": bags}


def main():
    binary, db, out = sys.argv[1:]
    env = {**os.environ, "DATABASE_URL": db, "HANDOFF_DEV": "1", "HANDOFF_ADDR": f":{PORT}", "HANDOFF_BASE_URL": f"http://10.0.2.2:{PORT}",
           "HANDOFF_SINGLE_ORG": "acme", "HANDOFF_SINGLE_ORG_NAME": "Acme Goods", "HANDOFF_ADMIN_EMAIL": "maya@acme.test"}
    threading.Thread(target=ThreadingHTTPServer(("127.0.0.1", PORT + 100), Model).serve_forever, daemon=True).start()
    server = subprocess.Popen([binary, "serve"], env=env)
    try:
        for _ in range(100):
            try:
                urllib.request.urlopen(BASE + "/healthz", timeout=1).close()
                break
            except OSError:
                time.sleep(0.2)
        who = seed()
        with open(out, "w", encoding="utf-8") as f:
            json.dump(who, f)
        print("ready", flush=True)
        server.wait()
    finally:
        server.terminate()


if __name__ == "__main__":
    main()
