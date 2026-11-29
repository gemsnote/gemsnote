#!/bin/sh
set -eu
cd /opt/gemsnote
log_dir=/opt/gemsnote/logs/worker
mkdir -p "$log_dir"
if [ "$(id -u)" -eq 0 ]; then
    touch "$log_dir/worker.log"
    chown worker:worker "$log_dir" "$log_dir/worker.log"
    exec su-exec worker:worker /opt/gemsnote/gemsnote-worker "$@" \
        >>"$log_dir/worker.log" 2>&1
fi
exec /opt/gemsnote/gemsnote-worker "$@" >>"$log_dir/worker.log" 2>&1
