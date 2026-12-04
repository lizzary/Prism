CREATE TABLE groups (
    id TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL CHECK(length(trim(name)) BETWEEN 1 AND 80),
    created_at TEXT NOT NULL,
    position INTEGER NOT NULL,
    active_config_id TEXT REFERENCES color_configs(id) ON DELETE SET NULL
);
CREATE TABLE color_configs (
    id TEXT PRIMARY KEY NOT NULL,
    group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK(length(trim(name)) BETWEEN 1 AND 40),
    position INTEGER NOT NULL
);
CREATE INDEX color_configs_group ON color_configs(group_id, position);
CREATE TABLE color_groups (
    id TEXT PRIMARY KEY NOT NULL,
    config_id TEXT NOT NULL REFERENCES color_configs(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK(length(trim(name)) BETWEEN 1 AND 40),
    color TEXT NOT NULL CHECK(color GLOB '#[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]'),
    position INTEGER NOT NULL
);
CREATE INDEX color_groups_config ON color_groups(config_id, position);
CREATE TABLE files (
    seq INTEGER PRIMARY KEY,
    id TEXT NOT NULL UNIQUE,
    group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    stored_name TEXT COLLATE prism_nocase NOT NULL,
    name TEXT NOT NULL,
    ext TEXT NOT NULL,
    kind TEXT NOT NULL CHECK(kind IN ('image','video')),
    width INTEGER NOT NULL, height INTEGER NOT NULL, duration REAL,
    size INTEGER NOT NULL CHECK(size >= 0),
    content_hash TEXT NOT NULL,
    created_at TEXT NOT NULL, imported_at TEXT NOT NULL,
    position INTEGER,
    note TEXT NOT NULL DEFAULT '' CHECK(length(note) <= 4000),
    tone TEXT,
    meta_rev INTEGER NOT NULL DEFAULT 0,
    search_name TEXT NOT NULL,
    UNIQUE(group_id, stored_name)
);
CREATE INDEX files_group ON files(group_id);
CREATE INDEX files_order ON files(group_id, position);
CREATE INDEX files_import ON files(imported_at);
CREATE INDEX files_hash ON files(content_hash);
CREATE TABLE group_covers (
    group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    file_seq INTEGER NOT NULL REFERENCES files(seq) ON DELETE CASCADE,
    ord INTEGER NOT NULL CHECK(ord BETWEEN 0 AND 7),
    PRIMARY KEY(group_id, ord), UNIQUE(group_id, file_seq)
);
CREATE TABLE file_colors (
    file_seq INTEGER NOT NULL REFERENCES files(seq) ON DELETE CASCADE,
    config_id TEXT NOT NULL REFERENCES color_configs(id) ON DELETE CASCADE,
    color_group_id TEXT NOT NULL REFERENCES color_groups(id) ON DELETE CASCADE,
    PRIMARY KEY(file_seq, config_id)
);
CREATE TABLE file_comfy (
    file_seq INTEGER PRIMARY KEY REFERENCES files(seq) ON DELETE CASCADE,
    model TEXT, seed TEXT, positive TEXT, negative TEXT,
    sampler TEXT, scheduler TEXT, steps INTEGER, cfg REAL, denoise REAL
);
CREATE TABLE file_model_tags (
    file_seq INTEGER NOT NULL REFERENCES files(seq) ON DELETE CASCADE,
    key TEXT NOT NULL, name TEXT NOT NULL, score REAL NOT NULL,
    PRIMARY KEY(file_seq, key)
);
CREATE INDEX file_model_tags_key ON file_model_tags(key);
CREATE TABLE file_user_tags (
    file_seq INTEGER NOT NULL REFERENCES files(seq) ON DELETE CASCADE,
    key TEXT NOT NULL, label TEXT NOT NULL, position INTEGER NOT NULL,
    PRIMARY KEY(file_seq, key)
);
CREATE INDEX file_user_tags_key ON file_user_tags(key);
CREATE TABLE file_hidden_tags (
    file_seq INTEGER NOT NULL REFERENCES files(seq) ON DELETE CASCADE,
    key TEXT NOT NULL, PRIMARY KEY(file_seq, key)
);
CREATE VIRTUAL TABLE fts_names USING fts5(search_name, tokenize='trigram');
CREATE VIRTUAL TABLE fts_prompts USING fts5(positive, negative, tokenize='trigram');
CREATE TRIGGER files_delete_search AFTER DELETE ON files BEGIN
    DELETE FROM fts_names WHERE rowid=old.seq;
    DELETE FROM fts_prompts WHERE rowid=old.seq;
END;
CREATE TABLE group_prefs (
    group_id TEXT PRIMARY KEY NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    view TEXT, board TEXT, export TEXT
);
CREATE TABLE gallery_prefs (key TEXT PRIMARY KEY NOT NULL, value TEXT NOT NULL);

CREATE TABLE index_records (
    file_seq INTEGER NOT NULL REFERENCES files(seq) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK(kind IN ('tagging','embedding','metadata')),
    built_by TEXT NOT NULL, built_at TEXT NOT NULL, content_hash TEXT NOT NULL,
    failed INTEGER NOT NULL CHECK(failed IN (0,1)),
    PRIMARY KEY(file_seq, kind)
);
CREATE TABLE embeddings (
    rowid INTEGER PRIMARY KEY,
    model_id TEXT NOT NULL, content_hash TEXT NOT NULL, built_at TEXT NOT NULL,
    UNIQUE(model_id, content_hash)
);
CREATE VIRTUAL TABLE vec_siglip2_base_16_224 USING vec0(embedding float[768] distance_metric=cosine);
CREATE VIRTUAL TABLE vec_siglip2_base USING vec0(embedding float[768] distance_metric=cosine);
CREATE VIRTUAL TABLE vec_siglip2_large USING vec0(embedding float[1024] distance_metric=cosine);

CREATE TABLE settings (key TEXT PRIMARY KEY NOT NULL, value TEXT NOT NULL CHECK(json_valid(value)));
CREATE TABLE library_state (key TEXT PRIMARY KEY NOT NULL, value TEXT NOT NULL);
CREATE TABLE activity_days (
    day TEXT PRIMARY KEY NOT NULL,
    seconds INTEGER NOT NULL DEFAULT 0, opened INTEGER NOT NULL DEFAULT 0,
    added INTEGER NOT NULL DEFAULT 0, removed INTEGER NOT NULL DEFAULT 0,
    files INTEGER NOT NULL DEFAULT 0, bytes INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE snapshots (
    id TEXT PRIMARY KEY NOT NULL, commit_hash TEXT NOT NULL,
    parent_id TEXT REFERENCES snapshots(id) ON DELETE SET NULL, name TEXT,
    created_at TEXT NOT NULL, source TEXT NOT NULL CHECK(source IN ('created','imported')),
    hidden INTEGER NOT NULL DEFAULT 0 CHECK(hidden IN (0,1)),
    totals TEXT NOT NULL, summary TEXT NOT NULL, details TEXT NOT NULL, previews TEXT NOT NULL
);
CREATE TABLE snapshot_baseline (
    kind TEXT NOT NULL CHECK(kind IN ('group','file','gallery')), entity_id TEXT NOT NULL,
    group_id TEXT, digest TEXT NOT NULL, content_hash TEXT, stored_path TEXT,
    PRIMARY KEY(kind, entity_id)
);
CREATE INDEX baseline_group ON snapshot_baseline(group_id);
CREATE TABLE mcp_keys (
    id TEXT PRIMARY KEY NOT NULL, name TEXT NOT NULL,
    secret_hash TEXT NOT NULL UNIQUE, last4 TEXT NOT NULL,
    created_at TEXT NOT NULL, last_used_at TEXT,
    future INTEGER NOT NULL CHECK(future IN (0,1)), permissions TEXT NOT NULL
);
CREATE TABLE mcp_key_groups (
    key_id TEXT NOT NULL REFERENCES mcp_keys(id) ON DELETE CASCADE,
    group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    PRIMARY KEY(key_id, group_id)
);
