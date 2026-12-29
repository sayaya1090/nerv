"""Offline design experiment. Input consists solely of the Go test's synthetic facts."""
import hashlib
import json
import sqlite3
import statistics
import sys
import tempfile
import time
from pathlib import Path

SCOPE = ("node", "secure", "team")
SCHEMA = Path(__file__).with_name("schema.sql").read_text()


def reference(events):
    """Independent in-memory projection of the ordered stream."""
    owners, live, ended = {}, {}, set()
    for case, kind, seat, value in events:
        if kind == "assign":
            owners[case] = (seat, value)
            live[case] = set()
        elif kind == "start" and owners[case][0] == seat and (case, value) not in ended:
            live[case].add(value)
        elif kind == "finish":
            ended.add((case, value))
            live[case].discard(value)
    return sorted((case, seat, "running" if state == "queued" and live[case] else state)
                  for case, (seat, state) in owners.items() if state != "archived")


def connect(path, scope):
    db = sqlite3.connect(path)
    try:
        db.executescript(SCHEMA)
        with db:
            db.execute("INSERT OR IGNORE INTO scope VALUES(1,?,?,?)", scope)
            if db.execute("SELECT node,zone,workspace FROM scope").fetchone() != scope:
                raise PermissionError("wrong partition")
        return db
    except Exception:
        db.close()
        raise


def apply(db, seq, event):
    case, kind, seat, value = event
    digest = hashlib.sha256(json.dumps(event).encode()).digest()
    with db:
        db.execute("BEGIN IMMEDIATE")
        last = db.execute("SELECT coalesce(max(seq),0) FROM applied").fetchone()[0]
        if seq <= last and db.execute("SELECT digest FROM applied WHERE seq=?", (seq,)).fetchone() == (digest,):
            return
        if seq != last + 1:
            raise ValueError("gap or changed source")
        db.execute("INSERT INTO applied VALUES(?,?)", (seq, digest))
        if kind == "assign":
            db.execute("""INSERT INTO cases VALUES(?,?) ON CONFLICT(id)
                          DO UPDATE SET state=excluded.state""", (case, value))
            db.execute("UPDATE case_assignments SET ended=? WHERE id=? AND ended IS NULL", (seq, case))
            db.execute("INSERT INTO case_assignments VALUES(?,?,?,NULL)", (case, seq, seat))
        elif kind in ("start", "finish"):
            column = "started" if kind == "start" else "finished"
            result = db.execute(f"""INSERT INTO agent_runs(id,run,seat,{column}) VALUES(?,?,?,?)
                                ON CONFLICT(id,run) DO UPDATE SET {column}=coalesce({column},excluded.{column})
                                WHERE seat=excluded.seat""", (case, value, seat, seq))
            if not result.rowcount:
                raise ValueError("run identity changed")
        else:
            raise ValueError("unknown event")


def read(db):
    return db.execute("SELECT * FROM work ORDER BY id").fetchall()


def seat_summary(db, seat):
    """Case-only UI projection for the trial. Activity is independent of ownership."""
    rows = db.execute("SELECT id,bucket FROM work WHERE seat=? ORDER BY id", (seat,)).fetchall()
    running = [case for case, bucket in rows if bucket == "running"]
    queued = [case for case, bucket in rows if bucket == "queued"]
    recent = [(case, "ok" if bucket == "done" else "error")
              for case, bucket in rows if bucket in ("done", "error")]
    active = db.execute("""SELECT 1 FROM agent_runs WHERE seat=?
                           AND started IS NOT NULL AND finished IS NULL LIMIT 1""", (seat,)).fetchone()
    return {
        "current_work": running, "running_count": len(running),
        "upcoming_work": queued[:20], "upcoming_total": len(queued),
        "recent_work": recent[:20], "recent_total": len(recent),
        "status": "running" if active else "scheduled" if queued else "idle",
    }


def replay(path, journal):
    db = connect(path, SCOPE)
    for seq, line in enumerate(journal.read_text().splitlines(), 1):
        apply(db, seq, json.loads(line))
    return db


def denied(action, error=PermissionError):
    try:
        action()
    except error:
        return
    raise AssertionError("expected rejection")


def guard(candidate, fallback):
    try:
        rows = candidate()
    except sqlite3.DatabaseError:
        return fallback
    return rows if rows == fallback else fallback


def lifecycle(db):
    # Only host code holds this registry. Each grant returns a revocable
    # count-only capability bound to a scope, a seat and a generation.
    grants = {}

    def register(feature, seat, scope, permitted):
        if not permitted or scope != SCOPE or feature in grants:
            raise PermissionError
        generation = object()
        grants[feature] = generation

        def count():
            if grants.get(feature) is not generation:
                raise PermissionError
            return db.execute("SELECT count(*) FROM work WHERE seat=? AND bucket='running'",
                              (seat,)).fetchone()[0]
        return count

    original = read(db)
    denied(lambda: register("custom", "ui", SCOPE, False))
    builtin = register("repo", "ui", SCOPE, True)
    custom = register("example.notifications", "qa", SCOPE, True)
    assert builtin() == 4 and custom() == 0
    denied(lambda: register("repo", "qa", SCOPE, True))
    for scope in [("other", "secure", "team"), ("node", "open", "team"), ("node", "secure", "other")]:
        denied(lambda: register("untrusted", "ui", scope, True))
    del grants["example.notifications"]
    denied(custom)
    renewed = register("example.notifications", "qa", SCOPE, True)
    denied(custom)
    assert renewed() == 0 and builtin() == 4
    del grants["repo"]
    denied(builtin)
    del grants["example.notifications"]
    denied(renewed)
    assert not grants and read(db) == original


def measure(fn):
    samples = []
    for _ in range(31):
        start = time.perf_counter_ns()
        fn()
        samples.append(time.perf_counter_ns() - start)
    return statistics.median(samples) / 1000


def trial(tmp, events, legacy):
    path, journal = tmp / "read.db", tmp / "input.jsonl"
    journal.write_text("".join(json.dumps(e) + "\n" for e in events))
    start = time.perf_counter_ns()
    db = replay(path, journal)
    rebuild = time.perf_counter_ns() - start
    expected = reference(events)
    rows = read(db)
    assert rows == expected and len(rows) == 12
    assert [row[1:] for row in rows] == [
        ("ui", "running"), ("ui", "queued"), ("qa", "done")
    ] * 4
    extras = sorted((case, "qa", "done") for case, seat, bucket in rows if bucket == "running")
    assert len(extras) == 4
    assert sorted(map(tuple, legacy)) == sorted(rows + extras)
    qa, ui = seat_summary(db, "qa"), seat_summary(db, "ui")
    assert qa["recent_total"] == 4 and ui["recent_total"] == 0
    assert ui["running_count"] == ui["upcoming_total"] == 4
    assert db.execute("SELECT count(*) FROM agent_runs WHERE seat='qa'").fetchone() == (8,)
    baseline = sorted(map(tuple, legacy))
    assert guard(lambda: rows, baseline) == baseline
    print("legacy-only rows:", extras)
    lifecycle(db)
    db.close()
    start = time.perf_counter_ns()
    db = connect(path, SCOPE)
    assert read(db) == rows
    restart = time.perf_counter_ns() - start
    print(f"SQLite {sqlite3.sqlite_version} replay={rebuild/1e6:.3f}ms reopen+read={restart/1e6:.3f}ms "
          f"median={measure(lambda: read(db)):.2f}us memory-reduce={measure(lambda: reference(events)):.2f}us "
          f"db={path.stat().st_size}B normalized={journal.stat().st_size}B")
    denied(lambda: connect(path, ("node", "open", "team")))
    db.close()
    db = replay(path, journal)  # duplicate delivery after restart
    assert read(db) == rows
    case = rows[0][0]
    seq = len(events)
    assert db.execute("SELECT count(*) FROM case_assignments").fetchone() == (24,)
    denied(lambda: db.execute("INSERT INTO case_assignments VALUES(?,?,?,NULL)",
                              (case, seq, "peer")), sqlite3.IntegrityError)
    db.rollback()
    denied(lambda: apply(db, seq, [case, "assign", "qa", "done"]), ValueError)
    denied(lambda: apply(db, seq+2, [case, "assign", "qa", "done"]), ValueError)
    denied(lambda: apply(db, seq+1, [case, "assign", "qa", "bad"]), sqlite3.IntegrityError)
    assert read(db) == rows
    # Transfer away and back. An old run cannot resume the new assignment.
    for kind, seat, value, bucket in [
        ("start", "peer", "collab", "running"),
        ("assign", "qa", "queued", "queued"),
        ("assign", "ui", "queued", "queued"),
        ("start", "ui", "resume", "running"),
        ("finish", "ui", "active-"+case, "running"),
        ("finish", "peer", "collab", "running"),
        ("finish", "ui", "resume", "queued"),
        ("assign", "ui", "done", "done"),
        ("assign", "ui", "queued", "queued"),
        ("assign", "ui", "error", "error"),
        ("assign", "ui", "archived", None),
    ]:
        event = [case, kind, seat, value]
        events.append(event)
        with journal.open("a") as f:
            f.write(json.dumps(event) + "\n")
        apply(db, len(events), event)
        assert read(db) == reference(events)
        assert db.execute("SELECT bucket FROM work WHERE id=?", (case,)).fetchone() == (
            (bucket,) if bucket else None)
        if seat == "peer":
            peer = seat_summary(db, seat)
            assert peer["status"] == ("running" if kind == "start" else "idle")
            assert peer["running_count"] == peer["recent_total"] == peer["upcoming_total"] == 0
        ui = seat_summary(db, "ui")
        terminal = bucket in ("done", "error")
        assert ui["recent_total"] == int(terminal)
        if terminal:
            assert ui["recent_work"] == [(case, "ok" if bucket == "done" else "error")]
    assert db.execute("SELECT count(*) FROM agent_runs WHERE id=? AND finished IS NOT NULL", (case,)).fetchone() == (4,)
    db.close()
    path.write_bytes(b"damaged trial database")
    final_rows = reference(events)
    assert guard(lambda: read(connect(path, SCOPE)), final_rows) == final_rows
    rebuilt = replay(tmp / "fresh.db", journal)
    assert read(rebuilt) == reference(events)
    assert rebuilt.execute("PRAGMA foreign_key_check").fetchall() == []
    assert rebuilt.execute("PRAGMA integrity_check").fetchone() == ("ok",)
    rebuilt.close()
    print("PASS parity, lifecycle, isolation, rollback, replay, late completion, parallel runs, recovery")
    print("PASS seat totals, collaborator activity, terminal status and reopen")


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("trial requires assertions")
    with tempfile.TemporaryDirectory() as directory:
        trial(Path(directory), **json.load(sys.stdin))
