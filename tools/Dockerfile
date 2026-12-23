# Helper image for the host scripts: OpenSSL >= 3.5 (ML-DSA, ML-KEM), curl
# built against it, and jq. macOS ships LibreSSL, which has neither ML-DSA
# nor ML-KEM.
FROM alpine:3.22
RUN apk add --no-cache openssl curl jq
COPY pki.sh /usr/local/bin/pki
RUN chmod 0755 /usr/local/bin/pki
WORKDIR /pki
