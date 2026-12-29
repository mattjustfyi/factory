-- The audit trail's database. PostgreSQL's image runs this once, as the owner,
-- when its volume is empty. After changing it, change existing databases by
-- hand.
--
-- The audit service signs in as audit_service, which can add records and read
-- them, but not change or delete one. The next script sets its password.
CREATE ROLE audit_service LOGIN;

-- One change event from Dgraph, just as it arrived: one field of one node.
-- Nothing is worked out until it's read, so nothing here ever needs changing.
CREATE TABLE changes (
  -- The order they arrived in, which is the order Dgraph committed them.
  seq         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  commit_ts   bigint NOT NULL,      -- Dgraph's number for the commit
  uid         bigint NOT NULL,      -- Dgraph's number for the node, or 0 if data was dropped
  field       text   NOT NULL COLLATE "C", -- such as JobOrder.problem
  operation   text   NOT NULL,      -- set or del, or drop-all and so on
  value       text   NOT NULL,      -- as JSON. For a link, the other node's uid
  value_type  text   NOT NULL,
  sent_at     timestamptz NOT NULL, -- when it reached Redpanda
  recorded_at timestamptz NOT NULL DEFAULT now()
);
-- Dgraph can send a commit twice, after a crash. The hash is because an index
-- can't hold a long value.
CREATE UNIQUE INDEX changes_once ON changes (commit_ts, uid, field, operation, md5(value));
CREATE INDEX changes_by_node ON changes (uid, field, seq);
-- For the jobs a machine was given.
CREATE INDEX changes_by_machine ON changes (value, seq) WHERE field = 'JobOrder.equipment';

-- Which record a node is, such as JobOrder and order-…-mix.
CREATE TABLE names (
  n       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  uid     bigint  NOT NULL,
  type    text    NOT NULL,
  id      text    NOT NULL COLLATE "C",
  -- True if it was already in the graph when the audit trail started, so its
  -- first change here isn't its creation.
  existed boolean NOT NULL,
  UNIQUE (uid, type, id)
);
CREATE INDEX names_by_id ON names (id);

GRANT SELECT, INSERT ON changes, names TO audit_service;
