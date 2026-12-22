# Build stage
FROM python:3.11-slim

ENV UV_PROJECT_ENVIRONMENT=/app/.venv \
	UV_LINK_MODE=copy \
	UV_PYTHON_DOWNLOADS=never \
	PIP_NO_CACHE_DIR=1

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

# The healthcheck timeout must exceed a full MAEST inference: the
# native Essentia call holds the GIL, so a worker busy embedding a track
# cannot answer uvicorn's worker pings until it finishes, and the default
# 5s timeout made the supervisor kill workers mid-request. A crashed
# worker is still detected immediately via process liveness; this timeout
# only bounds how long a genuinely hung worker may stall before restart.
CMD ["uvicorn", "audio_processor.main:app", "--host", "0.0.0.0", "--port", "8000", "--workers", "4", "--timeout-worker-healthcheck", "1800"]