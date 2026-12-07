FROM golang:1.26.11-alpine AS export
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY internal internal
COPY cmd/research-export cmd/research-export
RUN CGO_ENABLED=0 go build -trimpath -o /out/research-export ./cmd/research-export

FROM python:3.12-slim-bookworm
WORKDIR /app
ENV PYTHONDONTWRITEBYTECODE=1 OMP_NUM_THREADS=1 OPENBLAS_NUM_THREADS=1
RUN apt-get update && apt-get install -y --no-install-recommends libgomp1 && rm -rf /var/lib/apt/lists/*
COPY services/research/requirements.txt .
RUN pip install --disable-pip-version-check --no-cache-dir -r requirements.txt
COPY --from=export /out/research-export /usr/local/bin/
COPY services/research/ ./
USER 65534:65534
ENTRYPOINT ["python","run.py"]
