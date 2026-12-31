"""Print the release-only Xcode overrides from tools/release/mobile.py config."""
import json
import re
import sys

product = json.load(sys.stdin)["ios"]
if (product["application_id"] != "app.uniclipboard.UniClipboard"
        or not re.fullmatch(r"[0-9]+(?:\.[0-9]+){1,2}", product["version"])
        or not isinstance(product["build_number"], int) or product["build_number"] <= 0):
    sys.exit("Invalid iOS release identity")
print(f"""UNIC_APP_ID = {product['application_id']}
MARKETING_VERSION = {product['version']}
CURRENT_PROJECT_VERSION = {product['build_number']}
UNIC_SCHEME = uniclipboard
UNIC_ICON = Distribution
UNIC_SHARED_GROUP = group.$(UNIC_APP_ID).incoming-share
UNIC_ENTITLEMENTS = Distribution.entitlements""")
