#!/bin/sh
set -eu
workers=${GATEWAY_WORKERS:-auto}
if [ "$workers" != auto ]; then
    case "$workers" in
        0*|*[!0-9]*) echo "GATEWAY_WORKERS must be a positive integer or auto" >&2; exit 1 ;;
    esac
    sed -i -E "s/^worker_processes[[:space:]]+[^;]*;/worker_processes $workers;/" /etc/nginx/nginx.conf
fi
if [ ! -s /etc/nginx/tls/cert.pem ] || [ ! -s /etc/nginx/tls/key.pem ]; then
    umask 077
    openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
        -subj /CN=localhost -addext 'subjectAltName=DNS:localhost,IP:127.0.0.1' \
        -keyout /etc/nginx/tls/key.pem -out /etc/nginx/tls/cert.pem
fi
exec nginx -g 'daemon off;'
