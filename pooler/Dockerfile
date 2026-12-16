# PgBouncer in front of the shared Postgres: one pool per app database,
# transaction mode, TLS on both sides. The entrypoint writes the certificate,
# key and the one credential it needs from the environment (ECS secrets), so
# nothing sensitive is baked into the image. Client passwords are never here:
# PgBouncer authenticates clients from a table the control plane maintains and
# passes SCRAM through to the server (see docs/ARCHITECTURE.md, "Pooler").
FROM alpine:3.21
RUN apk add --no-cache pgbouncer ca-certificates curl gettext \
 && curl -fsSL https://truststore.pki.rds.amazonaws.com/global/global-bundle.pem -o /etc/pgbouncer/rds-ca.pem \
 && grep -q "BEGIN CERTIFICATE" /etc/pgbouncer/rds-ca.pem \
 && apk del curl \
 && adduser -D -u 1001 pooler \
 && chown -R pooler:pooler /etc/pgbouncer
COPY pgbouncer.ini.tmpl /etc/pgbouncer/pgbouncer.ini.tmpl
COPY entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh
USER pooler
EXPOSE 6432
# Busybox nc answers whether the listener is up; PgBouncer has no HTTP.
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s CMD nc -z 127.0.0.1 6432 || exit 1
ENTRYPOINT ["/entrypoint.sh"]
