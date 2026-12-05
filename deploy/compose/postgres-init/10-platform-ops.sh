#!/bin/sh
# Runs once, when the postgres data volume is first initialized.
# platform_ops is the operator role dev uses (plan KTD9, ID13): it can create
# databases and owns nothing it did not create. It gets no blanket read role
# (pg_read_all_data would expose every role's verifier in pg_authid); read
# access is granted table by table. Its password reaches PostgreSQL only as
# the SCRAM verifier secrets-init wrote, passed through the environment
# rather than psql's argv.
# platform_canary is a table owned by the superuser that platform_ops may read
# but not write, so tests can prove it cannot write a table it does not own.
set -eu

PLATFORM_OPS_VERIFIER=$(cat /secrets/bootstrap/platform-ops.scram)
[ -n "$PLATFORM_OPS_VERIFIER" ] || { echo "10-platform-ops.sh: platform-ops.scram is empty" >&2; exit 1; }
export PLATFORM_OPS_VERIFIER

psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<'SQL'
\getenv verifier PLATFORM_OPS_VERIFIER
CREATE ROLE platform_ops LOGIN CREATEDB PASSWORD :'verifier';
CREATE TABLE platform_canary (id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, note text NOT NULL);
INSERT INTO platform_canary (note) VALUES ('owned by the superuser');
GRANT SELECT ON platform_canary TO platform_ops;
SQL
