# The dty client for CI jobs. Alpine rather than scratch: GitLab CI runs job
# scripts with the image's shell, and dty needs CA certificates for https.
FROM alpine:3.21

RUN apk add --no-cache ca-certificates

ARG TARGETARCH
COPY dist/dty_linux_${TARGETARCH} /usr/local/bin/dty

ENTRYPOINT []
CMD ["dty", "--help"]
