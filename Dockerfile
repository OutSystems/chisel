# Base image pinned by DIGEST, not just by tag.
#
# `alpine:3.21` is a floating tag: whoever controls it controls what lands in
# our image, and the tag can be repointed after we have scanned it. The digest
# cannot. Raised by AppSec review (2026-11-25) and tracked as T9 in the threat
# model; Wiz SAST flags the unpinned form as CWE-829.
#
# The tag is kept alongside the digest on purpose -- it is what makes this
# legible to a human, and Dependabot's `docker` ecosystem (see
# .github/dependabot.yml) updates BOTH on a new 3.21 build, so pinning does not
# leave us stranded on a stale base.
FROM alpine:3.21@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab
RUN apk upgrade --no-cache && \
    apk add --no-cache ca-certificates
COPY chisel /app/
ENTRYPOINT ["/app/chisel"]
