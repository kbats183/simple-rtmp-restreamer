"""Print go test output and fail CI if a test or subtest was skipped."""

import json
import sys

skipped = []
for line in sys.stdin:
    event = json.loads(line)
    sys.stdout.write(event.get("Output", ""))
    # Go also emits a package-level skip for directories without test files.
    if event["Action"] == "skip" and event.get("Test"):
        skipped.append(f"{event['Package']}/{event['Test']}")

if skipped:
    sys.exit("Skipped tests:\n" + "\n".join(skipped))
