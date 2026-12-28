-- ==========================================================
-- 1. USERS TABLE (users)
-- ==========================================================
CREATE TABLE users (
    id BIGSERIAL PRIMARY KEY,
    first_name VARCHAR(100) NOT NULL,
    last_name VARCHAR(100) NOT NULL,
    email VARCHAR(255) NOT NULL UNIQUE,
    user_active BOOLEAN NOT NULL DEFAULT FALSE,
    password VARCHAR(255) NOT NULL,
    -- when an admin blocked the user; NULL when it is not blocked
    blocked_at TIMESTAMP WITH TIME ZONE NULL,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- ==========================================================
-- 2. TOKENS TABLE (tokens)
-- Supports: 'auth', 'refresh', 'activation', 'password_reset'
-- ==========================================================
CREATE TABLE tokens (
    id BIGSERIAL PRIMARY KEY,
    session_id UUID NULL,
    parent_id BIGINT NULL,
    user_id BIGINT NOT NULL,
    purpose VARCHAR(30) NOT NULL DEFAULT 'auth',
    token_hash VARCHAR(64) NOT NULL UNIQUE,
    user_agent TEXT NOT NULL DEFAULT '',
    ip_address VARCHAR(45) NOT NULL DEFAULT '',
    last_used_at TIMESTAMPTZ NULL,
    expires_at TIMESTAMP WITH TIME ZONE NOT NULL,
    revoked_at TIMESTAMP WITH TIME ZONE NULL,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,

    -- Links the token to the user (deletes all tokens if the user is deleted)
    CONSTRAINT fk_tokens_user
        FOREIGN KEY (user_id)
        REFERENCES users (id)
        ON DELETE CASCADE,

    -- Links the access_token to the refresh_token that issued it
    CONSTRAINT fk_tokens_parent
        FOREIGN KEY (parent_id)
        REFERENCES tokens (id)
        ON DELETE CASCADE,

    -- Ensures only valid token purposes are stored
    CONSTRAINT chk_tokens_purpose
        CHECK (purpose IN ('auth', 'refresh', 'activation', 'password_reset'))
);

-- ==========================================================
-- 3. PERFORMANCE INDEXES
-- ==========================================================
-- Speeds up session lookups by user and purpose (e.g., RevokeAllByUserIDAndPurpose)
CREATE INDEX idx_tokens_user_id_purpose ON tokens (user_id, purpose);

-- Speeds up parent token lookups (e.g., Logout revoking the linked refresh_token)
CREATE INDEX idx_tokens_parent_id ON tokens (parent_id) WHERE parent_id IS NOT NULL;

-- Speed up the periodic cleanup of the expired and the revoked tokens
-- (DeleteExpiredBefore): each batch reads only the rows it deletes
CREATE INDEX idx_tokens_expires_at ON tokens (expires_at);
CREATE INDEX idx_tokens_revoked_at ON tokens (revoked_at) WHERE revoked_at IS NOT NULL;

-- Speeds up session lookups by user and session (e.g., revoke active user sessions)
CREATE INDEX idx_tokens_user_session ON tokens (user_id, session_id) WHERE revoked_at IS NULL;

-- ==========================================================
-- 4. USER ROLES TABLE (user_roles)
-- The roles of each user, such as 'admin'; none for a regular user. The
-- roles are checked by the app (domain.KnownRoles), so a new one needs no
-- migration.
-- ==========================================================
CREATE TABLE user_roles (
    user_id BIGINT NOT NULL,
    role VARCHAR(50) NOT NULL,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,

    PRIMARY KEY (user_id, role),

    -- Deletes the roles of a user with the user
    CONSTRAINT fk_user_roles_user
        FOREIGN KEY (user_id)
        REFERENCES users (id)
        ON DELETE CASCADE
);

-- ==========================================================
-- 5. ADMIN ACTIONS TABLE (admin_actions)
-- The audit trail of the admins: who did what to which user, written in the
-- transaction of the action. No foreign key: the record of a deletion
-- outlives the deleted user.
-- ==========================================================
CREATE TABLE admin_actions (
    id BIGSERIAL PRIMARY KEY,
    actor_id BIGINT NOT NULL,
    action VARCHAR(50) NOT NULL,
    target_id BIGINT NOT NULL,
    details TEXT NULL,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX idx_admin_actions_actor_id ON admin_actions (actor_id);
CREATE INDEX idx_admin_actions_target_id ON admin_actions (target_id);
