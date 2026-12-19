#!/usr/bin/env bash
# Throwaway environment for end-to-end tests of one commit.
# Run from the repo root:
#   env.sh up <sha> <dir> [KEY=VALUE...]   build and start; extra pairs go to the service
#   env.sh sql <dir> <query>               query the test database
#   env.sh db-stop|db-start <dir>          simulate a database outage
#   env.sh down <dir>                      stop everything and delete the database
# <dir> must not exist yet. It holds src/, bin/, server.log and migrate.log.
set -euo pipefail

port=${QA_PORT:-18080}
command=${1:?command is required}
shift

# The project name keeps these containers and volumes apart from any others.
compose() {
	POSTGRES_PORT=${pg_port:-0} docker compose -p "counter-qa-$(basename "$dir" | tr -cd 'a-z0-9')" -f "$dir/src/compose.yaml" "$@"
}

stop_all() {
	if [[ -f $dir/server.pid ]]; then
		kill "$(cat "$dir/server.pid")" 2>/dev/null || true
		rm "$dir/server.pid"
	fi
	compose down -v
}

up() {
	local sha=$1
	dir=$2
	shift 2
	if curl -s -o /dev/null "http://127.0.0.1:$port"; then
		echo "port $port is in use; set QA_PORT" >&2
		exit 1
	fi
	mkdir "$dir"
	mkdir "$dir/src" "$dir/bin"
	git archive "$sha" | tar -x -C "$dir/src"
	(cd "$dir/src" && go build -o ../bin/ ./cmd/...)

	trap stop_all ERR
	pg_port=$(python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')
	echo "$pg_port" >"$dir/pg_port"
	compose up -d --wait postgres
	local db="postgres://counter:counter@127.0.0.1:$pg_port/counter?sslmode=disable"
	echo "$db" >"$dir/database_url"
	DATABASE_URL=$db "$dir/bin/migrate" -dir "$dir/src/db/migrations" up >"$dir/migrate.log" 2>&1

	# env -i: the service must not see API keys or settings from this shell.
	env -i PATH="$PATH" HOME="$HOME" DATABASE_URL="$db" ADDR="127.0.0.1:$port" "$@" \
		"$dir/bin/counter" >"$dir/server.log" 2>&1 &
	echo $! >"$dir/server.pid"
	curl -s -f --retry 20 --retry-delay 1 --retry-connrefused -o /dev/null "http://127.0.0.1:$port/healthz"
	trap - ERR
	echo "base_url=http://127.0.0.1:$port"
	echo "database_url=$db"
}

if [[ $command == up ]]; then
	up "$@"
	exit
fi

dir=${1:?dir is required}
pg_port=$(cat "$dir/pg_port")
case $command in
sql) compose exec -T postgres psql -U counter -d counter -At -c "$2" ;;
db-stop) compose stop postgres ;;
db-start) compose up -d --wait postgres ;;
down) stop_all ;;
*)
	echo "unknown command $command" >&2
	exit 1
	;;
esac
