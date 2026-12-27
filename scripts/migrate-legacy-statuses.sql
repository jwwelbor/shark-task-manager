-- Rewrites status names from before Shark 2.x to the ones the default workflows
-- use now. Each old database needs this once.
--
-- Back up the database first, then run:
--
--   sqlite3 shark-tasks.db < scripts/migrate-legacy-statuses.sql    (local)
--   turso db shell <db-name> < scripts/migrate-legacy-statuses.sql  (Turso)
--
-- If your project has its own workflow files, check that they define the new
-- names below. Tasks no longer have review, QA or approval steps, so tasks in
-- those statuses go back to development: save a list of them first if you need it.
--
-- Running it twice is safe. It sets updated_at on the rows it changes and does
-- not touch status history. It leaves the bug statuses repair_plan and
-- plan_review alone, because some workflows still define them.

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
UPDATE tech_debts SET status = 'blocked' WHERE status = 'on_hold';

COMMIT;
