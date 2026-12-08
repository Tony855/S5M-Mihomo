# syntax=docker/dockerfile:1
ARG GO_VERSION=1.27.4
ARG ALPINE_VERSION=3.24.4
ARG MIHOMO_VERSION=v1.19.31
ARG S6_OVERLAY_VERSION=3.2.3.2
ARG MIHOMO_AMD64_SHA256=04cf9f09671704f839ddbee2e93069dc831a4123a75281e725d1d96ab9ac1afc
ARG MIHOMO_ARM64_SHA256=9e0f11afbf38426b8bd88fdc594678f8161c57eccb4e1b77acb12b493904f1d4
ARG S6_OVERLAY_NOARCH_SHA256=5379750ed30a84bbd2e2dd74847ba6b5bd29cd0b2e3ea2ec58049b57eb2eda12
ARG S6_OVERLAY_X86_64_SHA256=e6befcc96a437a3831386ecfc51808c5d3e939dc5fe3c02ae9284599e8aa2408
ARG S6_OVERLAY_AARCH64_SHA256=b17f17a82e7a515c682a91edaf2ffdabb73f891981b6c1fd712115693a2f8b4c

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine3.24@sha256:0a5f7fe796599ff487605987432e7619ae45beeb2fba4c2ce0b907879932aebf AS go-builder
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/s5m-mihomo .

FROM alpine:${ALPINE_VERSION}@sha256:3f4d6b32e26703c6082839234f43769d5046b3ac7c910033911d1e71d8cd630a AS mihomo-fetch
ARG TARGETARCH
ARG MIHOMO_VERSION
ARG MIHOMO_AMD64_SHA256
ARG MIHOMO_ARM64_SHA256
RUN apk add --no-cache ca-certificates curl gzip
RUN set -eux; case "${TARGETARCH}" in amd64) asset="mihomo-linux-amd64-compatible-${MIHOMO_VERSION}.gz"; expected="${MIHOMO_AMD64_SHA256}" ;; arm64) asset="mihomo-linux-arm64-${MIHOMO_VERSION}.gz"; expected="${MIHOMO_ARM64_SHA256}" ;; *) echo "Unsupported architecture: ${TARGETARCH}" >&2; exit 1 ;; esac; curl --fail --show-error --silent --location --retry 3 --retry-all-errors "https://github.com/MetaCubeX/mihomo/releases/download/${MIHOMO_VERSION}/${asset}" -o /tmp/mihomo.gz; echo "${expected}  /tmp/mihomo.gz" | sha256sum -c -; gzip -dc /tmp/mihomo.gz > /mihomo; chmod 0755 /mihomo; /mihomo -v

FROM alpine:${ALPINE_VERSION}@sha256:3f4d6b32e26703c6082839234f43769d5046b3ac7c910033911d1e71d8cd630a AS s6-fetch
ARG TARGETARCH
ARG S6_OVERLAY_VERSION
ARG S6_OVERLAY_NOARCH_SHA256
ARG S6_OVERLAY_X86_64_SHA256
ARG S6_OVERLAY_AARCH64_SHA256
RUN apk add --no-cache ca-certificates curl xz tar
RUN set -eux; mkdir -p /rootfs /tmp/s6; base="https://github.com/just-containers/s6-overlay/releases/download/v${S6_OVERLAY_VERSION}"; curl --fail --show-error --silent --location --retry 3 "${base}/s6-overlay-noarch.tar.xz" -o /tmp/s6/noarch.tar.xz; echo "${S6_OVERLAY_NOARCH_SHA256}  /tmp/s6/noarch.tar.xz" | sha256sum -c -; case "${TARGETARCH}" in amd64) arch=x86_64; expected="${S6_OVERLAY_X86_64_SHA256}" ;; arm64) arch=aarch64; expected="${S6_OVERLAY_AARCH64_SHA256}" ;; *) echo "Unsupported S6 architecture: ${TARGETARCH}" >&2; exit 1 ;; esac; curl --fail --show-error --silent --location --retry 3 "${base}/s6-overlay-${arch}.tar.xz" -o /tmp/s6/arch.tar.xz; echo "${expected}  /tmp/s6/arch.tar.xz" | sha256sum -c -; tar -xJf /tmp/s6/noarch.tar.xz -C /rootfs; tar -xJf /tmp/s6/arch.tar.xz -C /rootfs

FROM alpine:${ALPINE_VERSION}@sha256:3f4d6b32e26703c6082839234f43769d5046b3ac7c910033911d1e71d8cd630a AS runtime
RUN apk add --no-cache ca-certificates tzdata libcap && addgroup -S -g 10001 s5m && adduser -S -D -H -u 10001 -G s5m s5m && mkdir -p /data /opt/mihomo
COPY --from=s6-fetch /rootfs/ /
WORKDIR /app
COPY --from=go-builder /out/s5m-mihomo /app/s5m-mihomo
COPY --from=mihomo-fetch /mihomo /opt/mihomo/mihomo
RUN setcap cap_net_admin+ep /opt/mihomo/mihomo && getcap /opt/mihomo/mihomo
COPY rootfs/ /
ENV S5M_ADDR=:8081 S5M_DATA_DIR=/data S5M_DB=/data/s5m.db S5M_CONFIG=/data/config.yaml S5M_BACKUP=/data/backups MIHOMO_API=http://127.0.0.1:9090 MIHOMO_CONFIG_PATH=/data/config.yaml S6_BEHAVIOUR_IF_STAGE2_FAILS=2
EXPOSE 8081 7890 5353/tcp 5353/udp
ENTRYPOINT ["/init"]
