#!/bin/sh
set -eu
cd /opt/gemsnote
mkdir -p /opt/gemsnote/logs/server
exec /opt/gemsnote/gemsnote -importPath github.com/gemsnote/gemsnote \
    -srcPath /opt/gemsnote/runtime -runMode prod "$@" \
    >>/opt/gemsnote/logs/server/server.log 2>&1
