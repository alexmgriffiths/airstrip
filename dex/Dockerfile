# The Dex OIDC broker plus a tiny entrypoint that renders its config from the
# environment (the official image is distroless, so we add a shell + envsubst).
FROM ghcr.io/dexidp/dex:v2.43.1 AS dex

FROM alpine:3.20
RUN apk add --no-cache bash ca-certificates gettext
COPY --from=dex /usr/local/bin/dex /usr/local/bin/dex
COPY config.tmpl.yaml /etc/dex/config.tmpl.yaml
COPY entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh \
 && adduser -D -u 1001 dex \
 && chown -R dex:dex /etc/dex
# Dex listens above 1024 and only writes its rendered config under /etc/dex.
USER dex
EXPOSE 5556 5557
ENTRYPOINT ["/entrypoint.sh"]
