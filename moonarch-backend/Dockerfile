FROM --platform=$BUILDPLATFORM golang:1.26.11-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -o /out/ ./cmd/api ./cmd/research-observe ./cmd/swap-signer

FROM alpine:3.22
RUN apk add --no-cache ca-certificates
COPY --from=build /out/api /usr/local/bin/moonarch-api
COPY --from=build /out/research-observe /usr/local/bin/research-observe
COPY --from=build /out/swap-signer /usr/local/bin/swap-signer
RUN mkdir -p /var/lib/moonarch-control /run/moonarch-signer /var/lib/moonarch-signer-state && chown 65532:65532 /var/lib/moonarch-control /run/moonarch-signer /var/lib/moonarch-signer-state
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/moonarch-api"]
