# Gives the audit service's user its password. PostgreSQL's image runs this
# once, after schema.sql.
psql --set=ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<'SQL'
\getenv password AUDIT_SERVICE_PASSWORD
ALTER ROLE audit_service PASSWORD :'password';
SQL
