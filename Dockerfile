# Build stage
FROM python:3.11-slim-bookworm AS builder

# Install build tools
RUN apt-get update && apt-get install -y --no-install-recommends \
    build-essential \
    g++ \
    cmake \
    && rm -rf /var/lib/apt/lists/*

# Download uv
COPY --from=ghcr.io/astral-sh/uv:latest /uv /uvx /bin/

WORKDIR /app

# Copy files
COPY pyproject.toml setup.py /app/
COPY src /app/src

# Build/install dependencies and C++ extension into a virtual environment
RUN uv venv /opt/venv
ENV PATH="/opt/venv/bin:$PATH"
RUN uv pip install .

# Runtime stage
FROM python:3.11-slim-bookworm

WORKDIR /app

# Copy virtual environment and source code
COPY --from=builder /opt/venv /opt/venv
COPY src /app/src

ENV PATH="/opt/venv/bin:$PATH"
EXPOSE 8000

CMD ["uvicorn", "src.main:app", "--host", "0.0.0.0", "--port", "8000"]
