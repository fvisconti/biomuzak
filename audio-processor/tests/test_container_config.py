"""Deployment-shape checks for the audio processor container.

These guard a real outage: uvicorn's multi-worker supervisor pings every
worker over a pipe and kills any worker that does not pong within
--timeout-worker-healthcheck (default 5s). MAEST inference is a CPU-bound
native call that holds the GIL, so a worker processing a track cannot answer
the ping until the embedding is done. With the default 5s, every real
embedding (several seconds, longer for long tracks) got its worker killed
mid-request, so the backend saw EOFs and the catalog stayed almost entirely
without embeddings. The Dockerfile must raise the healthcheck timeout to a
value that comfortably covers inference.
"""

import json
from pathlib import Path

AUDIO_PROCESSOR_DIR = Path(__file__).resolve().parent.parent
DOCKERFILE = AUDIO_PROCESSOR_DIR / "Dockerfile"

# Long tracks (DJ mixes) take minutes of inference under 4-way load; a
# crashed worker is still detected immediately via process liveness, so a
# generous ping timeout costs nothing except slower detection of true hangs.
MIN_HEALTHCHECK_TIMEOUT_SECONDS = 1800


def dockerfile_cmd():
    """Return the JSON CMD array from the Dockerfile."""
    for line in DOCKERFILE.read_text().splitlines():
        if line.startswith("CMD "):
            return json.loads(line[len("CMD "):])
    raise AssertionError("Dockerfile has no CMD")


def test_worker_healthcheck_timeout_covers_maest_inference():
    cmd = dockerfile_cmd()
    assert "--workers" in cmd
    flag = "--timeout-worker-healthcheck"
    assert flag in cmd, (
        "uvicorn's worker supervisor would kill workers mid-embedding "
        "with the 5s default ping timeout"
    )
    timeout = int(cmd[cmd.index(flag) + 1])
    assert timeout >= MIN_HEALTHCHECK_TIMEOUT_SECONDS
