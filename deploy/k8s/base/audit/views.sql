-- What the chatbot reads: the view history, as the user audit_reader, which can
-- read that view and nothing else. PostgreSQL's image runs this once, after
-- schema.sql. It's safe to run again, which is how an existing database gets it
-- and any change to it (scripts/audit-views.sh).
--
-- The view works out what internal/audit/history.go does for the Audit tab. A
-- test checks that the two agree.
DO $$ BEGIN
  CREATE ROLE audit_reader LOGIN CONNECTION LIMIT 5;
EXCEPTION WHEN duplicate_object THEN
END $$;

-- json_text is a JSON value as the page shows it. PostgreSQL can't read the
-- escape for a zero byte, so it's taken out.
CREATE OR REPLACE FUNCTION json_text(value text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
  SELECT CASE WHEN value LIKE '"%'
    THEN regexp_replace(value, '(?<!\\)((?:\\\\)*)\\u0000', '\1', 'g')::jsonb #>> '{}'
    ELSE value END
$$;

-- note_json is a changeNote's JSON, or null if it isn't JSON: someone signed in
-- to Dgraph could write anything there.
CREATE OR REPLACE FUNCTION note_json(value text) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE AS $$
BEGIN
  RETURN regexp_replace(json_text(value), '(?<!\\)((?:\\\\)*)\\u0000', '\1', 'g')::jsonb;
EXCEPTION WHEN data_exception THEN
  RETURN NULL;
END $$;

-- One row for each changed field.
CREATE OR REPLACE VIEW history AS
WITH nodes AS (
  -- Which record each node is, as last named.
  SELECT uid, (array_agg(type ORDER BY n DESC))[1] AS type,
    (array_agg(id ORDER BY n DESC))[1] AS id, bool_or(existed) AS existed
  FROM names GROUP BY uid
)
SELECT
  c.commit_ts AS commit,
  CASE WHEN note.j->>'at' ~ '^\d{4}-\d\d-\d\dT' AND pg_input_is_valid(note.j->>'at', 'timestamptz')
    THEN (note.j->>'at')::timestamptz ELSE c.sent_at END AS changed_at,
  CASE WHEN note.j IS NULL THEN 'unknown' ELSE note.j->>'service' END AS service,
  note.j->>'by' AS changed_by,
  note.j->>'because' AS why,
  note.j->>'job' AS job,
  CASE WHEN c.uid <> 0 THEN coalesce(mine.type, split_part(c.field, '.', 1)) END AS record_type,
  CASE WHEN c.uid <> 0 THEN coalesce(mine.id, 'node 0x' || to_hex(c.uid)) END AS record_id,
  CASE WHEN c.uid <> 0 THEN substr(c.field, strpos(c.field, '.') + 1) ELSE 'dropped' END AS field,
  CASE
    WHEN c.uid = 0 OR b.operation IS DISTINCT FROM 'set' THEN NULL
    WHEN b.value_type = 'uid' THEN coalesce(old_link.id, 'node 0x' || to_hex(b.value::bigint))
    ELSE json_text(b.value)
  END AS old_value,
  CASE
    WHEN c.uid = 0 THEN trim(regexp_replace(c.operation, '^drop-', '') || ' ' || c.field)
    WHEN c.operation <> 'set' THEN NULL
    WHEN c.value_type = 'uid' THEN coalesce(new_link.id, 'node 0x' || to_hex(c.value::bigint))
    ELSE json_text(c.value)
  END AS new_value,
  -- True if the field was last set before the audit trail started.
  c.uid <> 0 AND b.value IS NULL AND coalesce(mine.existed, false)
    AND substr(c.field, strpos(c.field, '.') + 1) <> 'id' AS old_unknown
FROM changes c
LEFT JOIN nodes mine ON mine.uid = c.uid
-- The same field's change before this one.
LEFT JOIN LATERAL (
  SELECT value, value_type, operation FROM changes
  WHERE uid = c.uid AND field = c.field AND seq < c.seq AND c.uid <> 0 ORDER BY seq DESC LIMIT 1
) b ON true
LEFT JOIN nodes new_link ON new_link.uid = CASE WHEN c.value_type = 'uid' THEN c.value::bigint END
LEFT JOIN nodes old_link ON old_link.uid = CASE WHEN b.value_type = 'uid' THEN b.value::bigint END
LEFT JOIN LATERAL (
  SELECT note_json(value) AS j FROM changes
  WHERE commit_ts = c.commit_ts AND field LIKE '%.changeNote' AND operation = 'set' ORDER BY seq LIMIT 1
) note ON true
WHERE c.field NOT LIKE '%.changeNote'
  -- The other side of a link that's shown already: every list in the schema,
  -- and a job's link to its response.
  AND c.field <> ALL (ARRAY[
    'Equipment.children', 'Equipment.properties', 'EquipmentClass.equipment', 'EquipmentClass.properties',
    'EquipmentClassProperty.equipmentProperties', 'JobOrder.jobResponse', 'JobResponse.materialActuals',
    'MaterialDefinition.lots', 'MaterialLot.materialActuals', 'OperationsRequest.workRequests',
    'WorkMaster.materialSpecifications', 'WorkRequest.jobOrders'])
  -- A write that changed nothing is left out, as is the ID of a record that was
  -- already there.
  AND (c.uid = 0 OR CASE WHEN c.operation = 'set'
      THEN b.value IS NULL OR b.operation = 'del' OR b.value <> c.value
      ELSE b.value IS NULL OR b.operation <> 'del' END)
  AND NOT (c.field LIKE '%.id' AND c.operation = 'set' AND b.value IS NULL AND coalesce(mine.existed, false));

GRANT SELECT ON history TO audit_reader;
