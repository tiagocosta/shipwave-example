-- Drop indexes explicitly before dropping tables
DROP INDEX IF EXISTS idx_tokens_revoked_at;
DROP INDEX IF EXISTS idx_tokens_expires_at;
DROP INDEX IF EXISTS idx_tokens_parent_id;
DROP INDEX IF EXISTS idx_tokens_user_id_purpose;
DROP INDEX IF EXISTS idx_tokens_user_session;
DROP INDEX IF EXISTS idx_admin_actions_actor_id;
DROP INDEX IF EXISTS idx_admin_actions_target_id;

-- Drop user_roles and tokens first because they hold foreign keys referencing users
DROP TABLE IF EXISTS admin_actions;
DROP TABLE IF EXISTS user_roles;
DROP TABLE IF EXISTS tokens;
DROP TABLE IF EXISTS users;
