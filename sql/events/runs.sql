-- owner: events
-- name: InsertSkinRun :one
INSERT INTO event_skin_runs(template,activity_id,name,definition,sha256,created_at,staged_by)
VALUES($1,$2,$3,$4::jsonb,$5,$6,$7)
RETURNING run_id;

-- name: GetSkinRun :one
SELECT run_id,template,activity_id,name,definition::text,sha256,created_at,staged_by
FROM event_skin_runs WHERE run_id=$1;

-- name: ListSkinRuns :many
SELECT run_id,template,activity_id,name,definition::text,sha256,created_at,staged_by
FROM event_skin_runs
WHERE ($1::bigint = 0 OR run_id < $1)
ORDER BY run_id DESC
LIMIT $2;
