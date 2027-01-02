# Gives the audit trail's two users their passwords. PostgreSQL's image runs
# this once, after the SQL. scripts/audit-views.sh runs it again, for a database
# that's already there.
psql --set=ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<'SQL'
\getenv service AUDIT_SERVICE_PASSWORD
ALTER ROLE audit_service PASSWORD :'service';
\getenv reader AUDIT_READER_PASSWORD
ALTER ROLE audit_reader PASSWORD :'reader';
SQL
