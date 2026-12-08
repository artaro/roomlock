# syntax=docker/dockerfile:1
# The migrate image (spec 007): golang-migrate plus this repo's SQL files.
# Run by the deploy's migration Job before any new API pod starts (R7).
# Build from api/:  docker build -f migrations.Dockerfile .
FROM migrate/migrate:v4.18.3
COPY migrations /migrations
USER 65532:65532
ENTRYPOINT ["migrate", "-path", "/migrations"]
