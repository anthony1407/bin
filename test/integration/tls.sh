#!/usr/bin/env bash
# HTTPS with bin's own certificate: aws-cli, rclone and curl over TLS on both
# ports, no plain HTTP, and a renewed certificate served without a restart.
# Needs openssl on the host.
source "$(dirname "$0")/lib.sh"

# new_cert <common name> replaces the certificate in $WORK/certs, as a renewal
# would. Subshell and relative names: openssl on Windows does not know /tmp.
new_cert() {
  (
    mkdir -p "$WORK/certs" && cd "$WORK/certs" || exit 1
    openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj "/CN=$1" -addext "subjectAltName=DNS:$HOST" \
      -keyout new.key -out new.pem >/dev/null 2>&1 || exit 1
    chmod 644 new.key # the container's user reads it
    mv new.key key.pem && mv new.pem cert.pem
  ) || { echo "openssl failed" >&2; exit 1; }
}
new_cert first

wait_ready() {
  for _ in $(seq 1 30); do
    docker exec "$HOST" bin healthcheck >/dev/null 2>&1 && return 0
    sleep 1
  done
  docker logs "$HOST" >&2
  exit 1
}
start_server -v "$(native "$WORK/certs"):/certs:ro" -e BIN_TLS_CERT=/certs/cert.pem -e BIN_TLS_KEY=/certs/key.pem
check "healthcheck finds the HTTPS console" "ok" "$(docker exec "$HOST" bin healthcheck 2>&1 && echo ok)"
check "the startup banner shows https" "Console:   https://" "$(docker logs "$HOST" 2>&1)"

tls_curl() { docker run --rm --network "$NET" -v "$WORK_NATIVE:/work" "$CURL_IMAGE" -s --cacert /work/certs/cert.pem "$@"; }
S3_URL=https://$HOST:$S3_PORT
CONSOLE=https://$HOST:$CONSOLE_PORT
check "console over HTTPS" "status=200" "$(tls_curl -w 'status=%{http_code}' "$CONSOLE/api/v1/health")"
check "S3 port over HTTPS" "status=200" "$(tls_curl -w 'status=%{http_code}' "$S3_URL/_health/live")"
check "an unknown issuer is refused by the client" "exit=60" "$(curl_ -s "$CONSOLE/api/v1/health"; echo "exit=$?")"
check "plain HTTP is not served" "status=400" "$(curl_ -s -o /dev/null -w 'status=%{http_code}' "http://$HOST:$CONSOLE_PORT/api/v1/health")"
check "the session cookie is Secure" "Secure" "$(tls_curl -D - -o /dev/null -H 'Content-Type: application/json' \
  --data '{"accessKey":"'"$AK"'","secretKey":"'"$SK"'"}' "$CONSOLE/api/v1/login" | grep -i '^set-cookie')"

tls_aws() {
  docker run --rm --network "$NET" -v "$WORK_NATIVE:/work" -w /work -e AWS_CA_BUNDLE=/work/certs/cert.pem \
    -e AWS_ACCESS_KEY_ID="$AK" -e AWS_SECRET_ACCESS_KEY="$SK" -e AWS_DEFAULT_REGION=us-east-1 -e AWS_MAX_ATTEMPTS=1 \
    "$AWS_CLI_IMAGE" --endpoint-url "$S3_URL" "$@" 2>&1
}
random_file big.bin 30000000
tls_aws s3 mb s3://secure >/dev/null
check "aws-cli: multipart upload" "upload:" "$(tls_aws s3 cp /work/big.bin s3://secure/big.bin --no-progress)"
tls_aws s3 cp s3://secure/big.bin /work/big.aws --no-progress >/dev/null
check "aws-cli: same content back" "SAME" "$(same big.bin big.aws)"

tls_rclone() {
  docker run --rm --network "$NET" -v "$WORK_NATIVE:/work" -w /work \
    -e RCLONE_CONFIG_REF_TYPE=s3 -e RCLONE_CONFIG_REF_PROVIDER=Other -e RCLONE_CONFIG_REF_ENDPOINT="$S3_URL" \
    -e RCLONE_CONFIG_REF_REGION=us-east-1 -e RCLONE_CONFIG_REF_ACCESS_KEY_ID="$AK" \
    -e RCLONE_CONFIG_REF_SECRET_ACCESS_KEY="$SK" "$RCLONE_IMAGE" --ca-cert /work/certs/cert.pem --retries 1 "$@" 2>&1
}
tls_rclone copyto /work/big.bin ref:secure/rclone.bin >/dev/null
tls_rclone copyto ref:secure/rclone.bin /work/big.rclone >/dev/null
check "rclone: same content back" "SAME" "$(same big.bin big.rclone)"

issuer() { curl_ -s -k -v "$CONSOLE/api/v1/health" 2>&1 | grep -i 'issuer:'; }
check "the first certificate is served" "CN=first" "$(issuer)"
new_cert second
for _ in $(seq 1 40); do
  [[ "$(issuer)" == *CN=second* ]] && break
  sleep 2
done
check "a renewed certificate is served without a restart" "CN=second" "$(issuer)"
check "  ... and logged" "TLS certificate reloaded" "$(docker logs "$HOST" 2>&1)"

run_bin() { docker run --rm -e BIN_ROOT_ACCESS_KEY="$AK" -e BIN_ROOT_SECRET_KEY="$SK" "$@" "$IMAGE" 2>&1; }
check "a certificate without its key is explained" "BIN_TLS_CERT and BIN_TLS_KEY must be set together" \
  "$(run_bin -e BIN_TLS_CERT=/certs/cert.pem)"
check "a missing file is named" "/certs/cert.pem" \
  "$(run_bin -e BIN_TLS_CERT=/certs/cert.pem -e BIN_TLS_KEY=/certs/key.pem)"

finish
