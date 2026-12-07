"""Reconcile per-stream Alertmanager routes with the persisted Restreamer settings."""

import hashlib
import json
import logging
import os
import time
from pathlib import Path
from urllib.request import Request, urlopen


REGISTRY = Path("/registry/streams.json")
CONFIG = Path("/config/alertmanager.json")
RELOAD = "http://alertmanager:9093/-/reload"


def configuration(streams):
    receivers = {"unassigned": {"name": "unassigned"}}
    routes = []
    for stream in sorted(streams, key=lambda entry: entry["name"]):
        matcher = "stream=" + json.dumps(stream["name"], ensure_ascii=False)
        for url in sorted(stream.get("webhooks", [])):
            receiver = "hook-" + hashlib.sha256(url.encode()).hexdigest()
            receivers[receiver] = {
                "name": receiver,
                "webhook_configs": [{
                    # URLs entered in the web UI are literal, not Go templates.
                    "url": url.replace("{", "%7B").replace("}", "%7D"),
                    "send_resolved": True,
                    "http_config": {"follow_redirects": False},
                    "payload": {
                        # Preserve names such as 01234 through YAML scalar parsing.
                        "stream": "{{ .GroupLabels.stream | toJson }}",
                        "problem": "{{ .GroupLabels.problem }}",
                        "status": "{{ .Status }}",
                    },
                }],
            }
            routes.append({
                "matchers": [matcher, 'service="restreamer-quality"'],
                "receiver": receiver,
                "continue": True,
            })
    return {
        "route": {
            "receiver": "unassigned",
            "group_by": ["stream", "problem"],
            "group_wait": "1s",
            "group_interval": "5s",
            "repeat_interval": "4h",
            "routes": routes,
        },
        "receivers": list(receivers.values()),
    }


def write_config(data):
    # Alertmanager runs as nobody. Both containers share this private volume.
    temporary = CONFIG.with_suffix(".tmp")
    temporary.write_bytes(data)
    os.chown(temporary, 65534, 65534)
    temporary.chmod(0o600)
    temporary.replace(CONFIG)


def main():
    os.umask(0o077)
    if not CONFIG.exists():
        write_config(json.dumps(configuration([])).encode())
    written = CONFIG.read_bytes()
    reload_pending = True
    while True:
        try:
            data = json.dumps(configuration(json.loads(REGISTRY.read_bytes()))).encode()
            if data != written:
                write_config(data)
                written = data
                reload_pending = True
        except (OSError, ValueError, TypeError, KeyError) as error:
            # A registry write may be in progress. Keep the last complete snapshot.
            logging.warning("Cannot read webhook settings (%s)", type(error).__name__)
        if reload_pending:
            try:
                with urlopen(Request(RELOAD, method="POST"), timeout=5):
                    reload_pending = False
            except OSError as error:
                logging.warning("Alertmanager reload pending (%s)", type(error).__name__)
        time.sleep(5)


if __name__ == "__main__":
    main()
