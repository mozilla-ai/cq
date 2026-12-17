# Combined cq-server image: frontend static build served by the Python backend.
#
# Build context must be the server/ directory:
#   docker build -t cq-server server/

# --- Stage 1: build the frontend static assets. ---

FROM node:26-slim AS frontend

# Node 25 and later do not bundle Corepack, so it is installed from npm.
RUN npm install -g corepack@0.37.0 && corepack enable

WORKDIR /build

COPY frontend/package.json frontend/pnpm-lock.yaml ./

# NOTE: This must follow the package.json copy.
# Corepack reads the pinned pnpm version from the packageManager field.
RUN corepack prepare --activate

RUN pnpm install --frozen-lockfile

COPY frontend/ .
RUN pnpm build

# --- Stage 2: Python backend with embedded frontend. ---

# The test matrix covers up to Python 3.13, so the image does not run ahead of it.
FROM python:3.13.18-slim

RUN apt-get update && apt-get install -y --no-install-recommends sqlite3 \
    && rm -rf /var/lib/apt/lists/*

COPY --from=ghcr.io/astral-sh/uv:0.11.3 /uv /uvx /bin/

WORKDIR /app

COPY backend/pyproject.toml backend/uv.lock ./

# Install dependencies first so this layer is cached independently of
# application code changes. The semsearch extra adds sqlite-vec, numpy,
# and httpx for optional semantic search (enabled at runtime by setting
# TOKEN_EMBEDDING_URL).
RUN uv sync --no-dev --frozen --no-install-project --extra semsearch

COPY backend/src/ src/
# Alembic config + migration scripts must ship in the image; the
# startup migration runner (`cq_server.migrations`) walks parents
# of its own __file__ looking for `alembic.ini` and the `versions/`
# directory referenced by it. Without these, importing the module
# raises at container start.
COPY backend/alembic.ini ./alembic.ini
COPY backend/alembic/ alembic/
RUN uv sync --no-dev --frozen --extra semsearch

# Copy the frontend build output into the package's static directory.
COPY --from=frontend /build/dist src/cq_server/static/

RUN addgroup --system app && adduser --system --ingroup app app \
    && mkdir -p /data && chown app:app /data
USER app

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    UV_COMPILE_BYTECODE=1 \
    CQ_DB_PATH=/data/cq.db \
    CQ_PORT=3000

# Semantic search (optional). Set TOKEN_EMBEDDING_URL to an embeddings
# endpoint to enable. SEMSEARCH_EMBEDDING_DIM defaults to 768 and must
# match the model's output dimension.
ENV TOKEN_EMBEDDING_URL=
ENV SEMSEARCH_EMBEDDING_DIM=768

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=2 \
    CMD python -c "import urllib.request; urllib.request.urlopen('http://localhost:${CQ_PORT}/health')"

LABEL org.opencontainers.image.source="https://github.com/mozilla-ai/cq" \
      org.opencontainers.image.description="cq knowledge store server" \
      org.opencontainers.image.licenses="Apache-2.0"

CMD ["/app/.venv/bin/cq-server"]
