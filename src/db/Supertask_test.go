package db

import (
	"database/sql"
	"os"
	"strings"
	"testing"
)

// PostgreSQL 15+ is required for the draft's MERGE statement.
func TestSaveSupertaskVersionRollback(t *testing.T) {
	dsn := os.Getenv("CODESTEP_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set CODESTEP_TEST_POSTGRES_DSN to run the PostgreSQL test")
	}
	for name, committed := range map[string]bool{"draft": false, "commit": true} {
		t.Run(name, func(t *testing.T) {
			conn, err := sql.Open("postgres", dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetMaxOpenConns(1) // Keep all temporary tables on the same session.
			original := db
			db = conn
			defer func() { db = original }()

			_, err = conn.Exec(`
				SET search_path TO pg_temp;
				CREATE TEMP TABLE t_supertask (supertask_id serial PRIMARY KEY, supertask_status_id int);
				CREATE TEMP TABLE t_supertask_user_right (supertask_id int, user_id int, supertask_right_type_id int);
				CREATE TEMP TABLE t_supertask_last_version (supertask_id int, last_version_number int);
				CREATE TEMP TABLE t_supertask_version (
					supertask_id int, version_number int, parent_version_number int, commited bool,
					author_user_id int, commit_message text, save_dtm timestamp, supertask_name text,
					supertask_desc varchar(512), supertask_logo_href text, supertask_object_json text,
					tasks_num int, max_total_score int, max_task_score text
				)`)
			if err != nil {
				t.Fatal(err)
			}

			desc := strings.Repeat("я", 512)
			v := SupertaskVersion{Commited: committed, AuthorUserId: 1, SupertaskDesc: desc + "я"}
			if err := SaveSupertaskVersion(&v); err == nil {
				t.Fatal("expected an error for the oversized description")
			}
			if v.SupertaskId != 0 || v.VersionNumber != 0 {
				t.Errorf("failed save returned task %d, version %d", v.SupertaskId, v.VersionNumber)
			}
			var rows int
			err = conn.QueryRow(`SELECT (SELECT COUNT(*) FROM t_supertask)
				+ (SELECT COUNT(*) FROM t_supertask_user_right)
				+ (SELECT COUNT(*) FROM t_supertask_last_version)
				+ (SELECT COUNT(*) FROM t_supertask_version)`).Scan(&rows)
			if err != nil {
				t.Fatal(err)
			}
			if rows != 0 {
				t.Errorf("failed save left %d rows", rows)
			}

			v.SupertaskDesc = desc
			if err := SaveSupertaskVersion(&v); err != nil {
				t.Fatal(err)
			}
			if v.SupertaskId == 0 || (committed && v.VersionNumber != 1) || (!committed && v.VersionNumber != 0) {
				t.Fatalf("retry returned task %d, version %d", v.SupertaskId, v.VersionNumber)
			}
			saved := v
			v.SupertaskDesc += "я"
			if err := SaveSupertaskVersion(&v); err == nil {
				t.Fatal("expected an error updating the existing task")
			}
			if v.VersionNumber != saved.VersionNumber {
				t.Fatal("failed update changed the version number")
			}

			var stored string
			err = conn.QueryRow(`
				SELECT supertask_desc FROM t_supertask_version
				JOIN t_supertask USING (supertask_id)
				JOIN t_supertask_last_version USING (supertask_id)
				JOIN t_supertask_user_right USING (supertask_id)
				WHERE supertask_id = $1 AND last_version_number = $2`, saved.SupertaskId, saved.VersionNumber).Scan(&stored)
			if err != nil {
				t.Fatal(err)
			}
			if stored != desc {
				t.Error("failed update did not preserve the saved description")
			}
		})
	}
}
