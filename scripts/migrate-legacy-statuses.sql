-- Rewrites old status names that `shark admin migrate statuses` cannot map.
-- For databases created before Shark 2.x. Uses the default workflows' status
-- names: if your project has its own workflow files, check the targets first.
--
-- Back up the database, then run this file followed by Shark's own migration:
--
--   sqlite3 shark-tasks.db < scripts/migrate-legacy-statuses.sql    (local)
--   turso db shell <db-name> < scripts/migrate-legacy-statuses.sql  (Turso)
--   shark admin migrate statuses            # dry run
--   shark admin migrate statuses --apply
--
-- Running it twice is safe. It sets updated_at on the rows it changes and does
-- not add status history.

BEGIN;

UPDATE tasks SET status = 'draft'
WHERE status IN ('ready_for_refinement', 'ready_for_refinement_tech');

UPDATE tasks SET status = 'completed' WHERE status = 'done';

UPDATE bugs SET status = 'completed' WHERE status = 'resolved';

UPDATE bugs SET status = 'development' WHERE status = 'in_progress';

UPDATE change_cards SET status = 'completed' WHERE status = 'done';

UPDATE tech_debts SET status = 'blocked' WHERE status = 'on_hold';

COMMIT;
