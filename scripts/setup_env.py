#!/usr/bin/env python3
"""Generate a local .env from .env.example with random development secrets.

Idempotent: never overwrites an existing .env file.
"""
import base64
import pathlib
import secrets
import string

ROOT = pathlib.Path(__file__).resolve().parent.parent
EXAMPLE = ROOT / ".env.example"
TARGET = ROOT / ".env"

if TARGET.exists():
    print(".env already exists; leaving it untouched.")
    raise SystemExit(0)

if not EXAMPLE.exists():
    raise SystemExit(".env.example not found")

alphabet = string.ascii_letters + string.digits
def password(length=28):
    return "".join(secrets.choice(alphabet) for _ in range(length))

content = EXAMPLE.read_text()
replacements = {
    "POSTGRES_PASSWORD": password(),
    "ADMIN_PASSWORD": password(),
    "GRAFANA_ADMIN_PASSWORD": password(),
    "ENCRYPTION_KEY_BASE64": base64.b64encode(secrets.token_bytes(32)).decode(),
}
pg_password = replacements["POSTGRES_PASSWORD"]
lines = []
for line in content.splitlines():
    key = line.split("=", 1)[0] if "=" in line and not line.lstrip().startswith("#") else None
    if key == "DATABASE_URL":
        line = line.replace("CHANGE_ME", pg_password)
    if key in replacements:
        line = f"{key}={replacements[key]}"
        replacements.pop(key)
    lines.append(line)
TARGET.write_text("\n".join(lines) + "\n")
TARGET.chmod(0o600)
print("Created .env with generated development secrets (mode 0600).")
print(f"Admin login: admin@example.test / see ADMIN_PASSWORD in .env")
