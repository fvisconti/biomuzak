"""Deployment-shape checks for the audio processor container.

The service runs MAEST embeddings on the host GPU. The essentia-tensorflow
wheel bundles a GPU-capable TensorFlow 2.5 build that loads libcudart.so.11.0
and libcudnn.so.8 at runtime; the image therefore needs a CUDA 11.x + cuDNN 8
runtime base and the compose service needs a GPU reservation. A single uvicorn
worker process is enough (requests are batched by the backend and queued), so
there is no multi-worker supervisor ping that could kill a worker mid-request.
TensorFlow must grow GPU memory on demand so it does not reserve the whole
card for the ~344 MB model.
"""

import json
from pathlib import Path

AUDIO_PROCESSOR_DIR = Path(__file__).resolve().parent.parent
DOCKERFILE = AUDIO_PROCESSOR_DIR / "Dockerfile"
COMPOSE = AUDIO_PROCESSOR_DIR.parent / "docker-compose.yml"


def dockerfile_text():
    return DOCKERFILE.read_text()


def dockerfile_cmd():
    """Return the JSON CMD array from the Dockerfile."""
    for line in dockerfile_text().splitlines():
        if line.startswith("CMD "):
            return json.loads(line[len("CMD "):])
    raise AssertionError("Dockerfile has no CMD")


def test_image_uses_cuda11_cudnn8_runtime_base():
    from_lines = [line for line in dockerfile_text().splitlines() if line.startswith("FROM ")]
    assert from_lines, "Dockerfile has no FROM"
    base = from_lines[0]
    assert "nvidia/cuda" in base and "11." in base and "cudnn8" in base, (
        "the bundled TensorFlow 2.5 build needs CUDA 11.x + cuDNN 8 runtime libs"
    )


def test_single_worker_process_for_gpu():
    cmd = dockerfile_cmd()
    assert "--workers" in cmd
    assert cmd[cmd.index("--workers") + 1] == "1", (
        "one uvicorn worker is enough; inference calls are serialized"
    )


def test_tensorflow_gpu_memory_grows_on_demand():
    # TF_FORCE_GPU_ALLOW_GROWTH stops TF from grabbing the whole 24 GB card:
    # it allocates only what the model and its activations need.
    assert "TF_FORCE_GPU_ALLOW_GROWTH=true" in dockerfile_text()


def test_compose_grants_gpu_and_keeps_cpu_small():
    compose = COMPOSE.read_text()
    assert "TF_FORCE_GPU_ALLOW_GROWTH=true" in compose
    assert "gpus: all" in compose or "capabilities: [gpu]" in compose
    # GPU does the heavy MAEST work; only a couple of cores are needed for
    # decode/API, so the default CPU quota stays low.
    assert "AUDIO_PROCESSOR_CPUS:-2" in compose
