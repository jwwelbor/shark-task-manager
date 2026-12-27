.bail on
-- Rewrites status names from before Shark 2.x to the ones the default workflows
-- use now. Each old database needs this once.
--
-- Before you run it:
--
--   1. Open the database once with a current shark binary (any read command
--      works), so the schema is current. An older schema can make a statement
--      fail.
--   2. Back up the database.
--
-- Then run:
--
--   sqlite3 -bail shark-tasks.db < scripts/migrate-legacy-statuses.sql  (local)
--   turso db shell <db-name> < scripts/migrate-legacy-statuses.sql      (Turso)
--
-- With .bail on (line 1) or -bail, sqlite3 stops at the first failing statement
-- and rolls back the open transaction, so nothing is half-migrated. I have not
-- checked whether the Turso shell accepts .bail. There, watch the output for
-- errors.
--
-- If any statement errors, restore the backup, fix the cause and run it again.
--
-- The last statements print one row per leftover status that looks old
-- (ready_for_* or in_*) and that this script does not map. If any rows are
-- printed, the script has left them as they are: map them by hand and run it
-- again, or restore the backup. Nothing is printed when every status was mapped.
--
-- If your project has its own workflow files, check that they define the new
-- names below. Tasks no longer have review, QA or approval steps, so tasks in
-- those statuses go back to development: save a list of them first if you need it.
--
-- Running it twice is safe. It sets updated_at on the rows it changes and does
-- not touch status history. The bug statuses repair_plan and plan_review become
-- development, as the default bug workflow aliases them.

BEGIN;

UPDATE epics SET status = 'research'
WHERE status IN ('in_research', 'ready_for_research');
UPDATE epics SET status = 'refinement'
WHERE status IN ('in_refinement', 'ready_for_refinement');
UPDATE epics SET status = 'design'
WHERE status IN ('in_design', 'ready_for_design');
UPDATE epics SET status = 'decomposition'
WHERE status IN ('in_decomposition', 'ready_for_decomposition');
UPDATE epics SET status = 'feature_review'
WHERE status IN ('in_feature_review', 'ready_for_feature_review');

UPDATE features SET status = 'assessment'
WHERE status IN ('in_assessment', 'ready_for_assessment');
UPDATE features SET status = 'research'
WHERE status IN ('in_research', 'ready_for_research');
UPDATE features SET status = 'specification'
WHERE status IN ('in_specification', 'ready_for_specification');
UPDATE features SET status = 'test_planning'
WHERE status IN ('in_test_planning', 'ready_for_test_planning');
UPDATE features SET status = 'task_generation'
WHERE status IN ('in_task_generation', 'ready_for_task_generation');
UPDATE features SET status = 'task_review'
WHERE status IN ('in_task_review', 'ready_for_task_review');
UPDATE features SET status = 'code_review'
WHERE status IN ('in_code_review', 'ready_for_code_review');
UPDATE features SET status = 'qa'
WHERE status IN ('in_qa', 'ready_for_qa');
UPDATE features SET status = 'approval'
WHERE status IN ('in_approval', 'ready_for_approval');

UPDATE tasks SET status = 'draft'
WHERE status IN ('todo', 'ready_for_refinement', 'ready_for_refinement_ba', 'ready_for_refinement_tech');
UPDATE tasks SET status = 'development'
WHERE status IN (
  'in_progress', 'in_development', 'ready_for_development',
  'in_code_review', 'ready_for_code_review', 'in_qa', 'ready_for_qa',
  'in_approval', 'ready_for_approval'
);
UPDATE tasks SET status = 'completed' WHERE status = 'done';

UPDATE bugs SET status = 'draft' WHERE status = 'reported';
UPDATE bugs SET status = 'development'
WHERE status IN ('in_progress', 'in_development', 'ready_for_development');
UPDATE bugs SET status = 'code_review'
WHERE status IN ('in_code_review', 'ready_for_code_review');
UPDATE bugs SET status = 'qa'
WHERE status IN ('in_qa', 'ready_for_qa');
UPDATE bugs SET status = 'completed' WHERE status = 'resolved';
UPDATE bugs SET status = 'development'
WHERE status IN ('repair_plan', 'plan_review');

UPDATE change_cards SET status = 'draft' WHERE status = 'proposed';
UPDATE change_cards SET status = 'development'
WHERE status IN ('in_development', 'ready_for_development');
UPDATE change_cards SET status = 'code_review'
WHERE status IN ('in_code_review', 'ready_for_code_review');
UPDATE change_cards SET status = 'qa'
WHERE status IN ('in_qa', 'ready_for_qa', 'in_verification', 'ready_for_verification');
UPDATE change_cards SET status = 'completed' WHERE status = 'done';
UPDATE change_cards SET status = 'cancelled' WHERE status = 'declined';

UPDATE tech_debts SET status = 'in_progress' WHERE status = 'progress';

SELECT 'unmapped', 'epics', status, COUNT(*) FROM epics
WHERE status LIKE 'ready\_for\_%' ESCAPE '\' OR status LIKE 'in\_%' ESCAPE '\'
GROUP BY status;
SELECT 'unmapped', 'features', status, COUNT(*) FROM features
WHERE status LIKE 'ready\_for\_%' ESCAPE '\' OR status LIKE 'in\_%' ESCAPE '\'
GROUP BY status;
SELECT 'unmapped', 'tasks', status, COUNT(*) FROM tasks
WHERE status LIKE 'ready\_for\_%' ESCAPE '\' OR status LIKE 'in\_%' ESCAPE '\'
GROUP BY status;
SELECT 'unmapped', 'bugs', status, COUNT(*) FROM bugs
WHERE status LIKE 'ready\_for\_%' ESCAPE '\' OR status LIKE 'in\_%' ESCAPE '\'
GROUP BY status;
SELECT 'unmapped', 'change_cards', status, COUNT(*) FROM change_cards
WHERE status LIKE 'ready\_for\_%' ESCAPE '\' OR status LIKE 'in\_%' ESCAPE '\'
GROUP BY status;
SELECT 'unmapped', 'tech_debts', status, COUNT(*) FROM tech_debts
WHERE (status LIKE 'ready\_for\_%' ESCAPE '\' OR status LIKE 'in\_%' ESCAPE '\')
  AND status <> 'in_progress'
GROUP BY status;

COMMIT;
