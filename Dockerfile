# Pinned by digest: a tag can be moved, a digest cannot. Dependabot
# (docker ecosystem, weekly) proposes the bump when the tag moves.
FROM alpine:3.21@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab
RUN apk upgrade --no-cache && \
    apk add --no-cache ca-certificates
COPY chisel /app/
ENTRYPOINT ["/app/chisel"]