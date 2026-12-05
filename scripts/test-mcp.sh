#!/usr/bin/env bash
# Disposable stores only; never reuse a deployment's database or Redis.
set -euo pipefail
project_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
test_prefix="gemsnote-mcp-test-${BASHPID}"
pg_name="${test_prefix}-postgres"
redis_name="${test_prefix}-redis"
pg_id=''
redis_id=''
cleanup(){
 [[ -z "$pg_id" ]] || docker rm -fv "$pg_id" >/dev/null 2>&1 || true
 [[ -z "$redis_id" ]] || docker rm -fv "$redis_id" >/dev/null 2>&1 || true
}
trap cleanup EXIT
pg_id=$(docker create --name "$pg_name" --label gemsnote.test=mcp -p 127.0.0.1:16433:5432 -e POSTGRES_USER=mcp_test -e POSTGRES_PASSWORD=mcp_test -e POSTGRES_DB=mcp_test postgres:18-alpine)
docker start "$pg_id" >/dev/null
redis_id=$(docker create --name "$redis_name" --label gemsnote.test=mcp -p 127.0.0.1:16392:6379 redis:7-alpine)
docker start "$redis_id" >/dev/null
ready=false
for attempt in {1..60}; do
 if docker exec "$pg_name" pg_isready -U mcp_test -d mcp_test >/dev/null 2>&1 && [[ $(docker exec "$redis_name" redis-cli ping) == PONG ]]; then ready=true;break;fi
 sleep 1
done
[[ "$ready" == true ]] || { echo 'Disposable MCP stores did not become ready' >&2;exit 1; }
cd "$project_root"
export GEMSNOTE_MCP_TEST_POSTGRES='postgres://mcp_test:mcp_test@127.0.0.1:16433/mcp_test?sslmode=disable'
export GEMSNOTE_MCP_TEST_REDIS='redis://127.0.0.1:16392/0'
go test -race -count=1 ./internal/mcp ./app/service ./app/controllers ./app/db ./internal/runtimeconfig
