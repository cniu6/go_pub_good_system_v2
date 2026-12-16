# syntax=docker/dockerfile:1

# Runtime image. Secrets, certificates, config.yaml and runtime data are NEVER
# baked in: they must be mounted at /app/config and /app/logs at run time.
FROM alpine:3.20

ENV WORKDIR=/app

WORKDIR ${WORKDIR}

# Only the static binary and the exec entrypoint are part of the image.
COPY build/hotgo ${WORKDIR}/hotgo
COPY deploy/docker/entrypoint.sh ${WORKDIR}/entrypoint.sh

# Empty, writable mount points for runtime configuration and logs. The
# application reads config.yaml, certificates, cache and disk queue from here.
RUN mkdir -p ${WORKDIR}/config ${WORKDIR}/logs \
    && chmod 0755 ${WORKDIR}/hotgo ${WORKDIR}/entrypoint.sh ${WORKDIR}/config ${WORKDIR}/logs

EXPOSE 8000

ENTRYPOINT ["./entrypoint.sh"]
