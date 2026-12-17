# Pinned by digest: a tag can be moved, a digest cannot. Dependabot
# (docker ecosystem, weekly) proposes the bump when the tag moves.
FROM alpine:3.21@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab
RUN apk upgrade --no-cache && \
    apk add --no-cache ca-certificates
COPY chisel /app/

# Run unprivileged. 65532 is the conventional "nonroot" UID; alpine has no
# such entry in /etc/passwd, which is fine because nothing here reads it.
# Consequence: this container can no longer bind a port below 1024. Chisel's
# default listen port is 8080, so the defaults are unaffected, but a
# deployment that passes --port 443 (or any port under 1024) must be changed.
USER 65532:65532

ENTRYPOINT ["/app/chisel"]