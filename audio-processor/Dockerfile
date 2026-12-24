# CUDA 11.x + cuDNN 8 runtime base: the TensorFlow 2.5 build bundled in
# essentia-tensorflow is GPU-capable but loads libcudart.so.11.0 and
# libcudnn.so.8 at runtime. The host NVIDIA driver (mounted by the
# nvidia-container-runtime) provides libcuda; the CUDA/cuDNN user-space
# libraries come from this base image.
FROM nvidia/cuda:11.8.0-cudnn8-runtime-ubuntu22.04

ENV DEBIAN_FRONTEND=noninteractive \
	UV_PROJECT_ENVIRONMENT=/app/.venv \
	UV_LINK_MODE=copy \
	UV_PYTHON_INSTALL_DIR=/opt/python \
	UV_PYTHON_DOWNLOADS=automatic \
	PIP_NO_CACHE_DIR=1 \
	# Never let TensorFlow grab the whole 24 GB card: allocate GPU memory on
	# demand so the process reserves only what MAEST needs to stay alive and
	# compute one batch.
	TF_FORCE_GPU_ALLOW_GROWTH=true

WORKDIR /app

# uv (pinned to the version that manages uv.lock)
COPY --from=ghcr.io/astral-sh/uv:0.8.18 /uv /usr/local/bin/uv

RUN apt-get update && apt-get install -y --no-install-recommends \
		build-essential \
		cmake \
		pkg-config \
		curl \
		ca-certificates \
		git \
		libfftw3-dev \
		libsamplerate0-dev \
		libyaml-dev \
		libtag1-dev \
		libavcodec-dev \
		libavformat-dev \
		libavutil-dev \
		zlib1g-dev \
		libchromaprint-dev \
		libeigen3-dev \
	&& rm -rf /var/lib/apt/lists/*

# Ubuntu 22.04 ships Python 3.10; the project pins >=3.11,<3.12, so install
# uv's standalone CPython 3.11 build.
RUN uv python install 3.11

# Copy dependency definitions first for better Docker caching
COPY pyproject.toml uv.lock ./

# Install dependencies (no project code yet). --frozen installs exactly what
# uv.lock pins, so image builds are reproducible.
RUN uv sync --frozen --no-install-project --no-dev

# Pre-download the MAEST model (discogs-maest-10s-pw-2, v2) at build time so
# the service needs no network access at runtime and every image is
# reproducible. The sha256 pins the exact artifact (a changed .pb would
# silently change every embedding the cosine index is built over); the
# location is overridable via MAEST_MODEL_PATH. ~344 MB.
RUN mkdir -p /models \
	&& curl -fsSL --retry 3 -o /models/discogs-maest-10s-pw-2.pb \
		https://essentia.upf.edu/models/feature-extractors/maest/discogs-maest-10s-pw-2.pb \
	&& echo "e0b2701cc35d89e9632a0948523aa70629ecbea98eef8d90d30ea0d8ae9d7ce3  /models/discogs-maest-10s-pw-2.pb" \
		| sha256sum -c -
ENV MAEST_MODEL_PATH=/models/discogs-maest-10s-pw-2.pb

# Copy the rest of the source code
COPY . .

# Install the project itself (the audio_processor package) into the venv
RUN uv sync --frozen --no-dev

ENV PATH="/app/.venv/bin:$PATH"

EXPOSE 8000

# A single worker process owns the cached MAEST graph and serializes inference
# via an in-process lock. With one worker there is no uvicorn supervisor ping
# that could kill the worker mid-inference (the old multi-worker failure mode).
CMD ["uvicorn", "audio_processor.main:app", "--host", "0.0.0.0", "--port", "8000", "--workers", "1"]
