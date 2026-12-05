#!/usr/bin/env python3
"""Asks addons.mozilla.org about an add-on version, and downloads it once signed.

    extension/amo.py status <addon-id> <version-id>
    extension/amo.py fetch  <addon-id> <version-id> <out.xpi>

Credentials come from ~/.config/amo.env (WEB_EXT_API_KEY, WEB_EXT_API_SECRET),
the same file extension/sign.sh reads. Nothing secret is printed.
"""
import base64, hashlib, hmac, json, os, secrets, sys, time, urllib.request

def creds():
    env = {}
    for line in open(os.environ.get("AMO_ENV", os.path.expanduser("~/.config/amo.env"))):
        k, _, v = line.strip().partition("=")
        env[k] = v
    return env["WEB_EXT_API_KEY"], env["WEB_EXT_API_SECRET"]

def jwt():
    iss, secret = creds()
    b64 = lambda b: base64.urlsafe_b64encode(b).rstrip(b"=")
    now = int(time.time())
    head = b64(json.dumps({"alg": "HS256", "typ": "JWT"}).encode())
    body = b64(json.dumps({"iss": iss, "jti": secrets.token_hex(16), "iat": now, "exp": now + 60}).encode())
    sig = b64(hmac.new(secret.encode(), head + b"." + body, hashlib.sha256).digest())
    return (head + b"." + body + b"." + sig).decode()

def get(url):
    req = urllib.request.Request(url, headers={"Authorization": "JWT " + jwt(), "User-Agent": "chit-extension-tools"})
    return urllib.request.urlopen(req, timeout=60)

def version(addon, vid):
    return json.load(get(f"https://addons.mozilla.org/api/v5/addons/addon/{addon}/versions/{vid}/"))

if __name__ == "__main__":
    cmd, addon, vid = sys.argv[1:4]
    v = version(addon, vid)
    f = v.get("file") or {}
    if cmd == "status":
        print(json.dumps({"version": v.get("version"), "channel": v.get("channel"), "file_status": f.get("status"),
                          "is_signed": bool(f.get("url")) and f.get("status") == "public"}))
    elif cmd == "fetch":
        if f.get("status") != "public" or not f.get("url"):
            sys.exit(f"not signed yet: {f.get('status')}")
        data = get(f["url"]).read()
        open(sys.argv[4], "wb").write(data)
        print(f"saved {len(data)} bytes to {sys.argv[4]}")
