FROM golang:1.26.11-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
RUN CGO_ENABLED=0 go build -trimpath -o /out/ ./cmd/api ./cmd/research-observe

FROM alpine:3.22
RUN apk add --no-cache ca-certificates
COPY --from=build /out/api /usr/local/bin/moonarch-api
COPY --from=build /out/research-observe /usr/local/bin/research-observe
RUN mkdir -p /var/lib/moonarch-control && chown 65532:65532 /var/lib/moonarch-control
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/moonarch-api"]
