PRAGMA foreign_keys=ON;
PRAGMA busy_timeout=5000;
PRAGMA journal_mode=WAL;
CREATE TABLE IF NOT EXISTS models(
 id INTEGER PRIMARY KEY, name TEXT UNIQUE NOT NULL, endpoint TEXT NOT NULL, model TEXT NOT NULL,
 protocol TEXT NOT NULL, effort TEXT NOT NULL, stream INTEGER NOT NULL, key_env TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS clients(
 id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '', pairing_key TEXT NOT NULL, password_hash BLOB NOT NULL,
 enabled INTEGER NOT NULL DEFAULT 1, group_name TEXT NOT NULL, note TEXT NOT NULL,
 last_seen INTEGER NOT NULL DEFAULT 0, platform TEXT DEFAULT '', catalog TEXT NOT NULL DEFAULT '[]'
);
CREATE TABLE IF NOT EXISTS worker_salt(id INTEGER PRIMARY KEY CHECK(id=1),salt BLOB NOT NULL);
INSERT OR IGNORE INTO worker_salt VALUES(1,randomblob(32));
CREATE UNIQUE INDEX IF NOT EXISTS worker_identity ON clients(password_hash) WHERE enabled=1 AND length(password_hash)>0;
CREATE TABLE IF NOT EXISTS retired_worker_tags(tag TEXT PRIMARY KEY NOT NULL);
CREATE TRIGGER IF NOT EXISTS retire_worker_tag BEFORE UPDATE OF password_hash ON clients
 WHEN length(OLD.password_hash)=64 AND OLD.password_hash!=NEW.password_hash BEGIN
 INSERT OR IGNORE INTO retired_worker_tags VALUES(OLD.password_hash);
END;
CREATE TABLE IF NOT EXISTS client_groups(name TEXT PRIMARY KEY NOT NULL);
CREATE TRIGGER IF NOT EXISTS client_group_add AFTER INSERT ON clients BEGIN
 INSERT OR IGNORE INTO client_groups VALUES(NEW.group_name);
END;
CREATE TRIGGER IF NOT EXISTS client_group_move AFTER UPDATE OF group_name ON clients BEGIN
 INSERT OR IGNORE INTO client_groups VALUES(NEW.group_name);
END;
CREATE TABLE IF NOT EXISTS python_tools(
 id INTEGER PRIMARY KEY,
 name TEXT NOT NULL UNIQUE,description TEXT NOT NULL,code TEXT NOT NULL,parameters TEXT NOT NULL,
 revision INTEGER NOT NULL DEFAULT 1,author TEXT NOT NULL,updated INTEGER NOT NULL DEFAULT(unixepoch())
);
CREATE TABLE IF NOT EXISTS remote_actions(
 task_id INTEGER NOT NULL REFERENCES tasks,author TEXT NOT NULL,call_id TEXT NOT NULL,
 digest TEXT NOT NULL,status TEXT NOT NULL,result TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(task_id,author,call_id)
);
CREATE TABLE IF NOT EXISTS receipt(
 client_id INTEGER REFERENCES clients, nonce BLOB, received INTEGER NOT NULL DEFAULT(unixepoch()),PRIMARY KEY(client_id,nonce)
);
CREATE TABLE IF NOT EXISTS projects(
 id INTEGER PRIMARY KEY, name TEXT UNIQUE NOT NULL, source TEXT NOT NULL, branch TEXT NOT NULL,
 model_id INTEGER REFERENCES models, agents INTEGER DEFAULT 2, minutes INTEGER DEFAULT 30, tokens INTEGER DEFAULT 100000,
 calls_limit INTEGER DEFAULT 10000, interval INTEGER DEFAULT 0, next_poll INTEGER DEFAULT 0, cursor TEXT DEFAULT '', sync_error TEXT DEFAULT '', ci_hash BLOB,
 infinite INTEGER NOT NULL DEFAULT 0, schedule_minutes INTEGER NOT NULL DEFAULT 0, next_schedule INTEGER NOT NULL DEFAULT 0,
 schedule_error TEXT NOT NULL DEFAULT '', auto_update INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS prompts(
 id INTEGER PRIMARY KEY, body TEXT NOT NULL, origin TEXT NOT NULL, scope TEXT NOT NULL DEFAULT 'code', created INTEGER DEFAULT(unixepoch())
);
CREATE TABLE IF NOT EXISTS tasks(
 id INTEGER PRIMARY KEY,project_id INTEGER NOT NULL REFERENCES projects,model_id INTEGER NOT NULL REFERENCES models,
 module TEXT NOT NULL,kind TEXT NOT NULL,sha TEXT NOT NULL,origin TEXT NOT NULL,
 prompt_id INTEGER NOT NULL REFERENCES prompts,prompt_text TEXT NOT NULL DEFAULT '',
 agents INTEGER NOT NULL,minutes INTEGER NOT NULL,tokens INTEGER NOT NULL,calls_limit INTEGER NOT NULL DEFAULT 10000,calls_used INTEGER NOT NULL DEFAULT 0,used INTEGER DEFAULT 0,
 state TEXT DEFAULT 'queued',detail TEXT DEFAULT '',created INTEGER DEFAULT(unixepoch()),started INTEGER,finished INTEGER,
 infinite INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS auto_commit ON tasks(project_id,sha) WHERE origin!='manual' AND kind='commit';
CREATE INDEX IF NOT EXISTS queue ON tasks(state,id);
CREATE TABLE IF NOT EXISTS members(
 task_id INTEGER REFERENCES tasks, name TEXT NOT NULL, state TEXT NOT NULL, completed INTEGER DEFAULT 0,
 PRIMARY KEY(task_id,name)
);
CREATE TABLE IF NOT EXISTS calls(
 id INTEGER PRIMARY KEY, task_id INTEGER NOT NULL REFERENCES tasks, author TEXT NOT NULL,
 call_id TEXT NOT NULL, tool TEXT NOT NULL, created INTEGER DEFAULT(unixepoch())
);
CREATE INDEX IF NOT EXISTS activity ON calls(task_id,id);
CREATE INDEX IF NOT EXISTS task_reports ON calls(task_id,id) WHERE tool='submit_review';
-- Never reassign external handles after a task, project or thread is purged.
CREATE TABLE IF NOT EXISTS deleted_ids(kind TEXT PRIMARY KEY, highest INTEGER NOT NULL);
CREATE TRIGGER IF NOT EXISTS preserve_tool_id AFTER DELETE ON python_tools BEGIN
 INSERT INTO deleted_ids(kind,highest) VALUES('python_tools',OLD.id)
 ON CONFLICT(kind) DO UPDATE SET highest=max(highest,excluded.highest);
END;
CREATE TABLE IF NOT EXISTS findings(
 id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL REFERENCES projects, title TEXT NOT NULL, severity TEXT NOT NULL,
 path TEXT NOT NULL, line INTEGER NOT NULL, evidence TEXT NOT NULL, recommendation TEXT NOT NULL, impact TEXT NOT NULL,
 cwe TEXT NOT NULL, state TEXT DEFAULT 'open', created INTEGER DEFAULT(unixepoch()),
 cause TEXT NOT NULL DEFAULT '', chain TEXT NOT NULL DEFAULT '', author_task INTEGER,
 author_member TEXT NOT NULL DEFAULT '', review_decision TEXT NOT NULL DEFAULT '',
 review_reason TEXT NOT NULL DEFAULT '', duplicate_of INTEGER NOT NULL DEFAULT 0,
 withdrawn_reason TEXT NOT NULL DEFAULT '', withdrawn_at INTEGER, updated INTEGER,
 source TEXT NOT NULL DEFAULT 'manual', related_ids TEXT NOT NULL DEFAULT '[]', exploit TEXT NOT NULL DEFAULT '',
 UNIQUE(project_id,title,path,line)
);
CREATE TABLE IF NOT EXISTS knowledge(
 id INTEGER PRIMARY KEY, kind TEXT NOT NULL, title TEXT NOT NULL, body TEXT NOT NULL,
 source INTEGER REFERENCES tasks, state TEXT NOT NULL, created INTEGER DEFAULT(unixepoch()), UNIQUE(kind,title,body)
);
CREATE VIRTUAL TABLE IF NOT EXISTS terms USING fts5(title,body);
CREATE TABLE IF NOT EXISTS memory_paths(
 note_id INTEGER PRIMARY KEY REFERENCES knowledge,path TEXT NOT NULL UNIQUE COLLATE NOCASE,digest TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS memory_revisions(
 id INTEGER PRIMARY KEY,path TEXT NOT NULL,backup TEXT NOT NULL UNIQUE,action TEXT NOT NULL,actor TEXT NOT NULL,
 folder INTEGER NOT NULL,created INTEGER DEFAULT(unixepoch())
);
CREATE TABLE IF NOT EXISTS dream_config(id INTEGER PRIMARY KEY CHECK(id=1),model_id INTEGER REFERENCES models,revision INTEGER NOT NULL DEFAULT 0);
INSERT OR IGNORE INTO dream_config(id) VALUES(1);
CREATE TABLE IF NOT EXISTS dream_runs(
 id INTEGER PRIMARY KEY,model_id INTEGER NOT NULL REFERENCES models,reason TEXT NOT NULL,status TEXT NOT NULL,summary TEXT NOT NULL DEFAULT '',
 steps INTEGER NOT NULL DEFAULT 0,started INTEGER NOT NULL DEFAULT(unixepoch()),finished INTEGER
);
CREATE TABLE IF NOT EXISTS dream_log(run_id INTEGER NOT NULL REFERENCES dream_runs,step INTEGER NOT NULL,action TEXT NOT NULL,target TEXT NOT NULL,ok INTEGER NOT NULL,PRIMARY KEY(run_id,step));
UPDATE dream_runs SET status='interrupted',finished=unixepoch() WHERE status='running';
CREATE INDEX IF NOT EXISTS knowledge_topic ON knowledge(kind,state,trim(title),id);
CREATE TABLE IF NOT EXISTS dreams(
 root INTEGER PRIMARY KEY REFERENCES knowledge, body TEXT NOT NULL, automatic INTEGER NOT NULL,
 source_count INTEGER NOT NULL, created INTEGER DEFAULT(unixepoch())
);
CREATE TABLE IF NOT EXISTS dream_members(
 note_id INTEGER PRIMARY KEY REFERENCES knowledge, root INTEGER NOT NULL REFERENCES dreams ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS dream_sources ON dream_members(root);
CREATE VIEW IF NOT EXISTS visible_knowledge AS
 SELECT k.id,k.kind,k.title,coalesce(d.body,k.body) AS body,CASE WHEN d.root IS NULL THEN k.source END AS source,
 k.state,k.created,d.automatic,d.source_count
 FROM knowledge k LEFT JOIN dream_members m ON m.note_id=k.id LEFT JOIN dreams d ON d.root=k.id
 WHERE m.root IS NULL OR m.root=k.id;
CREATE TABLE IF NOT EXISTS recommendations(
 task_id INTEGER REFERENCES tasks, knowledge_id INTEGER REFERENCES knowledge, PRIMARY KEY(task_id,knowledge_id)
);
UPDATE tasks SET state='paused',detail='服务意外中断，进度已保留，请手动继续运行',finished=unixepoch() WHERE state='running';
UPDATE members SET state='paused' WHERE state IN ('running','waiting') AND task_id IN (SELECT id FROM tasks WHERE state='paused');
CREATE TABLE IF NOT EXISTS agent_messages(
 id INTEGER PRIMARY KEY,task_id INTEGER NOT NULL REFERENCES tasks,member INTEGER NOT NULL,body TEXT NOT NULL,
 state TEXT NOT NULL DEFAULT 'pending',answer TEXT NOT NULL DEFAULT '',created INTEGER DEFAULT(unixepoch()),answered INTEGER
);
CREATE INDEX IF NOT EXISTS messages_pending ON agent_messages(task_id,member,state,id);
CREATE TABLE IF NOT EXISTS agent_turns(
 id INTEGER PRIMARY KEY,task_id INTEGER NOT NULL REFERENCES tasks,member INTEGER NOT NULL,part INTEGER NOT NULL,round INTEGER NOT NULL,
 state TEXT NOT NULL DEFAULT 'generating',content TEXT NOT NULL DEFAULT '',reasoning TEXT NOT NULL DEFAULT '',
 truncated INTEGER NOT NULL DEFAULT 0,created INTEGER NOT NULL DEFAULT(unixepoch())
);
CREATE INDEX IF NOT EXISTS turns_history ON agent_turns(task_id,member,id);
UPDATE agent_turns SET state='interrupted' WHERE state IN ('generating','executing');

CREATE TABLE IF NOT EXISTS guardian_assets(
 id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL, endpoint TEXT NOT NULL DEFAULT '', service TEXT NOT NULL DEFAULT '',
 version TEXT NOT NULL DEFAULT '', owner TEXT NOT NULL DEFAULT '', notes TEXT NOT NULL DEFAULT '',
 os TEXT NOT NULL DEFAULT '', mac TEXT NOT NULL DEFAULT '', ports TEXT NOT NULL DEFAULT '', service_list TEXT NOT NULL DEFAULT '', acknowledged INTEGER NOT NULL DEFAULT 0,
 created INTEGER DEFAULT(unixepoch()), updated INTEGER DEFAULT(unixepoch())
);
CREATE TABLE IF NOT EXISTS guardian_risks(
 id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL DEFAULT 0, title TEXT NOT NULL DEFAULT '', asset TEXT NOT NULL, severity TEXT NOT NULL DEFAULT 'high', advisory TEXT NOT NULL DEFAULT '',
 evidence TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'open', acknowledged INTEGER NOT NULL DEFAULT 0,
 created INTEGER DEFAULT(unixepoch()), updated INTEGER DEFAULT(unixepoch())
);
CREATE TABLE IF NOT EXISTS guardian_endpoints(
 id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL, address TEXT NOT NULL DEFAULT '', os TEXT NOT NULL DEFAULT '', version TEXT NOT NULL DEFAULT '',
 ports TEXT NOT NULL DEFAULT '', mac TEXT NOT NULL DEFAULT '', services TEXT NOT NULL DEFAULT '', acknowledged INTEGER NOT NULL DEFAULT 0,
 status TEXT NOT NULL DEFAULT 'offline', last_seen INTEGER, notes TEXT NOT NULL DEFAULT '',
 source TEXT NOT NULL DEFAULT 'manual',
 created INTEGER DEFAULT(unixepoch()), updated INTEGER DEFAULT(unixepoch())
);
CREATE TABLE IF NOT EXISTS guardian_tools(
 id INTEGER PRIMARY KEY, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '', params TEXT NOT NULL DEFAULT '',
 version TEXT NOT NULL DEFAULT '1', state TEXT NOT NULL DEFAULT 'active',
 created INTEGER DEFAULT(unixepoch()), updated INTEGER DEFAULT(unixepoch())
);
CREATE TABLE IF NOT EXISTS guardian_tasks(
 id INTEGER PRIMARY KEY, name TEXT NOT NULL, kind TEXT NOT NULL DEFAULT 'scheduled', scope TEXT NOT NULL DEFAULT '',
 interval_minutes INTEGER NOT NULL DEFAULT 0, state TEXT NOT NULL DEFAULT 'active', last_run INTEGER, next_run INTEGER,
 notes TEXT NOT NULL DEFAULT '', created INTEGER DEFAULT(unixepoch()), updated INTEGER DEFAULT(unixepoch())
);
CREATE TABLE IF NOT EXISTS guardian_alerts(
 id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL DEFAULT 0, kind TEXT NOT NULL DEFAULT 'risk', asset TEXT NOT NULL DEFAULT '', target TEXT NOT NULL DEFAULT '',
 message TEXT NOT NULL DEFAULT '', acknowledged INTEGER NOT NULL DEFAULT 0, occurred INTEGER DEFAULT(unixepoch()),
 created INTEGER DEFAULT(unixepoch())
);
CREATE TABLE IF NOT EXISTS guardian_memory(
 id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL DEFAULT 0, title TEXT NOT NULL, body TEXT NOT NULL, source TEXT NOT NULL DEFAULT '手动',
 state TEXT NOT NULL DEFAULT 'active', created INTEGER DEFAULT(unixepoch()), updated INTEGER DEFAULT(unixepoch())
);
CREATE TABLE IF NOT EXISTS guardian_forum_topics(
 id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL DEFAULT 0, title TEXT NOT NULL, body TEXT NOT NULL DEFAULT '', author TEXT NOT NULL DEFAULT '我',
 pinned INTEGER NOT NULL DEFAULT 0, locked INTEGER NOT NULL DEFAULT 0,
 created INTEGER DEFAULT(unixepoch()), updated INTEGER DEFAULT(unixepoch())
);
CREATE TABLE IF NOT EXISTS guardian_forum_posts(
 id INTEGER PRIMARY KEY, topic_id INTEGER NOT NULL REFERENCES guardian_forum_topics, author TEXT NOT NULL DEFAULT '我',
 body TEXT NOT NULL, created INTEGER DEFAULT(unixepoch())
);
CREATE INDEX IF NOT EXISTS guardian_forum_replies ON guardian_forum_posts(topic_id,id);
CREATE INDEX IF NOT EXISTS guardian_memory_project ON guardian_memory(project_id,updated DESC,id DESC);
CREATE INDEX IF NOT EXISTS guardian_forum_project ON guardian_forum_topics(project_id,pinned DESC,updated DESC,id DESC);
CREATE TABLE IF NOT EXISTS guardian_approvals(
 id INTEGER PRIMARY KEY, task_id INTEGER NOT NULL REFERENCES tasks, member TEXT NOT NULL, call_id TEXT NOT NULL,
 target TEXT NOT NULL, finding TEXT NOT NULL, plan TEXT NOT NULL, risk TEXT NOT NULL DEFAULT '',
 status TEXT NOT NULL DEFAULT 'pending', decision TEXT NOT NULL DEFAULT '', created INTEGER DEFAULT(unixepoch()), decided INTEGER,
 UNIQUE(task_id,member,call_id)
);
