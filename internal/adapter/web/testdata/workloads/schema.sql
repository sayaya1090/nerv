PRAGMA foreign_keys = ON;
CREATE TABLE IF NOT EXISTS scope (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    node TEXT NOT NULL, zone TEXT NOT NULL, workspace TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS applied (
    seq INTEGER PRIMARY KEY, digest BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS cases (
    id TEXT PRIMARY KEY NOT NULL,
    state TEXT NOT NULL CHECK(state IN ('queued','done','error','archived'))
);
CREATE TABLE IF NOT EXISTS case_assignments (
    id TEXT NOT NULL REFERENCES cases,
    epoch INTEGER NOT NULL REFERENCES applied,
    seat TEXT NOT NULL,
    ended INTEGER REFERENCES applied CHECK(ended > epoch),
    PRIMARY KEY(id,epoch,seat)
);
CREATE UNIQUE INDEX IF NOT EXISTS one_owner ON case_assignments(id) WHERE ended IS NULL;
CREATE INDEX IF NOT EXISTS by_seat ON case_assignments(seat,id) WHERE ended IS NULL;
CREATE TABLE IF NOT EXISTS agent_runs (
    id TEXT NOT NULL REFERENCES cases,
    run TEXT NOT NULL,
    seat TEXT NOT NULL,
    started INTEGER REFERENCES applied,
    finished INTEGER REFERENCES applied,
    PRIMARY KEY(id,run)
);
CREATE INDEX IF NOT EXISTS live_runs ON agent_runs(id,seat,started) WHERE finished IS NULL;
CREATE VIEW IF NOT EXISTS work AS
SELECT c.id, a.seat, CASE
    WHEN c.state IN ('done','error') THEN c.state
    WHEN EXISTS (SELECT 1 FROM agent_runs r WHERE r.id=c.id AND r.seat=a.seat
                 AND r.started>=a.epoch AND r.finished IS NULL) THEN 'running'
    ELSE 'queued' END AS bucket
FROM cases c JOIN case_assignments a USING(id)
WHERE a.ended IS NULL AND c.state!='archived';
