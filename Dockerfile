FROM golang:1.23 AS builder
ARG TARGETOS
ARG TARGETARCH

WORKDIR /workspace

# Download dependencies first so this layer is cached independently of source changes.
COPY go.mod go.mod
COPY go.sum go.sum
RUN go mod download

# Copy source.
COPY cmd/      cmd/
COPY api/      api/
COPY internal/ internal/

RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} \
    go build -a -ldflags="-s -w" -o manager cmd/main.go

# Distroless: no shell, no package manager, minimal attack surface.
FROM gcr.io/distroless/static:nonroot
WORKDIR /
COPY --from=builder /workspace/manager .
USER 65532:65532
ENTRYPOINT ["/manager"]
