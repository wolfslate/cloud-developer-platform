#!/bin/sh
# Runs once, when the postgres data volume is first initialized.
# platform_ops is the operator role dev uses (plan KTD9): it can create
# databases and read all data, and owns nothing it did not create. Its
# password reaches PostgreSQL only as the SCRAM verifier secrets-init wrote.
# platform_canary is a table owned by the superuser, so tests can prove that
# platform_ops cannot write to a table it does not own.
set -eu

psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" \
  -v verifier="$(cat /secrets/bootstrap/platform-ops.scram)" <<'SQL'
CREATE ROLE platform_ops LOGIN CREATEDB PASSWORD :'verifier';
GRANT pg_read_all_data TO platform_ops;
CREATE TABLE platform_canary (id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, note text NOT NULL);
INSERT INTO platform_canary (note) VALUES ('owned by the superuser');
SQL
