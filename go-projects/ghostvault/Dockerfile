# GhostVault image — build from repository root (vaultcrypto replace):
#   docker build -f go-projects/ghostvault/Dockerfile .
# Buildkit reads go-projects/ghostvault/Dockerfile.dockerignore automatically.

FROM golang:1.25-alpine AS build
WORKDIR /src/go-projects/ghostvault
RUN apk add --no-cache git
COPY go-libs/vaultcrypto /src/go-libs/vaultcrypto
COPY go-projects/ghostvault/go.mod go-projects/ghostvault/go.sum ./
RUN go mod download
COPY go-projects/ghostvault/ .
RUN CGO_ENABLED=0 go build -o /gvsvd ./cmd/gvsvd \
	&& CGO_ENABLED=0 go build -o /gvmcp ./cmd/gvmcp \
	&& CGO_ENABLED=0 go build -o /gvctl ./cmd/gvctl

FROM alpine:3.20
RUN apk add --no-cache ca-certificates poppler-utils tesseract-ocr tesseract-ocr-data-eng \
	&& addgroup -g 65532 ghostvault \
	&& adduser -D -u 65532 -G ghostvault ghostvault
WORKDIR /app
COPY --from=build /gvsvd /usr/local/bin/gvsvd
COPY --from=build /gvmcp /usr/local/bin/gvmcp
COPY --from=build /gvctl /usr/local/bin/gvctl
COPY --from=build /src/go-projects/ghostvault/configs/gvsvd.yaml /etc/ghostvault/gvsvd.yaml
RUN mkdir -p /mnt/vault && chown -R ghostvault:ghostvault /app /mnt/vault
ENV GV_CONFIG_FILE=/etc/ghostvault/gvsvd.yaml
USER ghostvault:ghostvault
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/gvsvd"]
