# The build stage runs on the builder's native platform and cross-compiles
# (CGO is disabled), so only the final stage is per target platform and no
# emulation is needed to build.
FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe AS build
WORKDIR /src
COPY go.mod go.sum ./
# proxy_ca is an optional build secret for builders behind a TLS-intercepting
# proxy; it never reaches the image.
RUN --mount=type=secret,id=proxy_ca \
    --mount=type=cache,target=/go/pkg/mod \
    if [ -f /run/secrets/proxy_ca ]; then export SSL_CERT_FILE=/run/secrets/proxy_ca; fi; \
    go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY scripts/collect-licenses.sh ./scripts/collect-licenses.sh
ARG VERSION=dev
ARG BUILD_DATE=unknown
ARG TARGETOS
ARG TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath \
    -ldflags "-s -w -X 'main.version=${VERSION}' -X 'main.buildDate=${BUILD_DATE}'" \
    -o /out/ctrld-ai ./cmd/ctrld-ai && \
    sh ./scripts/collect-licenses.sh /out/ctrld-ai /out/third-party

# distroless/static: CA certificates, tzdata and a nonroot user (65532), no
# shell or package manager. The binary writes nothing to disk, so the image
# runs with a read-only root filesystem.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
LABEL org.opencontainers.image.title="ctrld-ai" \
      org.opencontainers.image.description="Independent MCP server for Control D" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=build /out/ctrld-ai /usr/local/bin/ctrld-ai
COPY LICENSE /usr/share/licenses/ctrld-ai/LICENSE
COPY --from=build /out/third-party /usr/share/licenses/ctrld-ai/third-party
USER 65532:65532
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --start-interval=2s --retries=3 \
    CMD ["/usr/local/bin/ctrld-ai", "-healthcheck"]
ENTRYPOINT ["/usr/local/bin/ctrld-ai"]
