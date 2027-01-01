# syntax=docker/dockerfile:1
# The backup image (spec 017 section 6.4): Postgres's own tools and server, age to encrypt,
# rclone to store. The `backup` CronJob runs it, and restore-cluster.sh uses its tools.
# The server must have the same major version as deploy/base/postgres.yaml.
FROM postgres:17-alpine
RUN apk add --no-cache age rclone
COPY backup.sh /usr/local/bin/backup
# rclone's remote `r2`. The endpoint and the credential come from the Secret `backup`.
ENV HOME=/work \
    RCLONE_CONFIG=/dev/null \
    RCLONE_CONFIG_R2_TYPE=s3 \
    RCLONE_CONFIG_R2_PROVIDER=Cloudflare \
    RCLONE_CONFIG_R2_NO_CHECK_BUCKET=true
USER 70:70
ENTRYPOINT []
CMD ["backup"]
