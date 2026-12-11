package app

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const maxRestoreUpload = 128 << 20

var restoreMu sync.Mutex

var requiredBackupColumns = map[string][]string{
	"users":    {"id", "username", "password_hash", "role", "enabled"},
	"proxies":  {"id", "name", "mode", "type", "server", "port", "source_cidr", "config_json", "enabled"},
	"settings": {"key", "value"},
}

func validateBackupProxyRecords(db *sql.DB) error {
	rows, err := db.Query(`SELECT id, name, mode, type, server, port, source_cidr, config_json, enabled FROM proxies ORDER BY id`)
	if err != nil {
		return fmt.Errorf("读取备份代理记录失败: %w", err)
	}
	defer rows.Close()

	validator := &App{}
	for rows.Next() {
		var p Proxy
		var extraJSON string
		var enabled int
		if err := rows.Scan(&p.ID, &p.Name, &p.Mode, &p.Type, &p.Server, &p.Port, &p.SourceCIDR, &extraJSON, &enabled); err != nil {
			return fmt.Errorf("读取备份代理记录失败: %w", err)
		}
		if enabled != 0 && enabled != 1 {
			return fmt.Errorf("备份代理 %d 的 enabled 值无效", p.ID)
		}
		if err := json.Unmarshal([]byte(extraJSON), &p.Extra); err != nil || p.Extra == nil {
			return fmt.Errorf("备份代理 %d 的扩展配置不是有效 JSON 对象", p.ID)
		}
		p.Enabled = enabled == 1
		if validationErr := validator.validateProxy(&p); validationErr != "" {
			return fmt.Errorf("备份代理 %d 无效: %s", p.ID, validationErr)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("遍历备份代理记录失败: %w", err)
	}
	return nil
}

func validateBackupUserRecords(db *sql.DB) error {
	rows, err := db.Query(`SELECT id, username, password_hash, role, enabled FROM users ORDER BY id`)
	if err != nil {
		return fmt.Errorf("读取备份用户记录失败: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id int64
		var username, passwordHash, role string
		var enabled int
		if err := rows.Scan(&id, &username, &passwordHash, &role, &enabled); err != nil {
			return fmt.Errorf("读取备份用户记录失败: %w", err)
		}
		if strings.TrimSpace(username) == "" {
			return fmt.Errorf("备份用户 %d 的用户名不能为空", id)
		}
		if strings.TrimSpace(passwordHash) == "" {
			return fmt.Errorf("备份用户 %d 的密码哈希不能为空", id)
		}
		if strings.TrimSpace(role) == "" {
			return fmt.Errorf("备份用户 %d 的角色不能为空", id)
		}
		if enabled != 0 && enabled != 1 {
			return fmt.Errorf("备份用户 %d 的 enabled 值无效", id)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("遍历备份用户记录失败: %w", err)
	}
	return nil
}

func sqliteFileURI(path string, readOnly bool) string {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	if readOnly {
		u.RawQuery = "mode=ro"
	}
	return u.String()
}

func validateBackupDatabase(path string) error {
	db, err := sql.Open("sqlite", sqliteFileURI(path, true))
	if err != nil {
		return fmt.Errorf("打开备份数据库失败: %w", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	var integrity string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil {
		return fmt.Errorf("SQLite 完整性检查失败: %w", err)
	}
	if integrity != "ok" {
		return fmt.Errorf("备份数据库完整性检查未通过: %s", integrity)
	}

	for table, required := range requiredBackupColumns {
		var objectType string
		if err := db.QueryRow("SELECT type FROM sqlite_master WHERE name = ?", table).Scan(&objectType); err != nil {
			return fmt.Errorf("备份数据库缺少必要表 %s: %w", table, err)
		}
		if objectType != "table" {
			return fmt.Errorf("备份数据库对象 %s 必须是实际数据表", table)
		}

		rows, err := db.Query("PRAGMA table_info(" + table + ")")
		if err != nil {
			return fmt.Errorf("检查备份表 %s 失败: %w", table, err)
		}
		columns := make(map[string]bool)
		for rows.Next() {
			var cid int
			var name, dataType string
			var notNull, primaryKey int
			var defaultValue any
			if err := rows.Scan(&cid, &name, &dataType, &notNull, &defaultValue, &primaryKey); err != nil {
				rows.Close()
				return fmt.Errorf("读取备份表 %s 结构失败: %w", table, err)
			}
			columns[name] = true
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("读取备份表 %s 结构失败: %w", table, err)
		}
		rows.Close()
		for _, column := range required {
			if !columns[column] {
				return fmt.Errorf("备份数据库缺少必要字段 %s.%s", table, column)
			}
		}
	}
	foreignKeyRows, err := db.Query("PRAGMA foreign_key_check")
	if err != nil {
		return fmt.Errorf("检查备份数据库外键失败: %w", err)
	}
	if foreignKeyRows.Next() {
		var tableName, parentTable string
		var rowID sql.NullInt64
		var foreignKeyID int
		if err := foreignKeyRows.Scan(&tableName, &rowID, &parentTable, &foreignKeyID); err != nil {
			foreignKeyRows.Close()
			return fmt.Errorf("读取备份数据库外键错误失败: %w", err)
		}
		foreignKeyRows.Close()
		return fmt.Errorf("备份数据库存在外键约束错误: table=%s parent=%s", tableName, parentTable)
	}
	if err := foreignKeyRows.Err(); err != nil {
		foreignKeyRows.Close()
		return fmt.Errorf("读取备份数据库外键检查结果失败: %w", err)
	}
	foreignKeyRows.Close()

	if err := validateBackupUserRecords(db); err != nil {
		return err
	}

	var adminCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM users WHERE lower(trim(role)) = 'admin' AND enabled = 1").Scan(&adminCount); err != nil {
		return fmt.Errorf("检查管理员账户失败: %w", err)
	}
	if adminCount == 0 {
		return errors.New("备份数据库没有启用的管理员账户，拒绝恢复")
	}
	if err := validateBackupProxyRecords(db); err != nil {
		return err
	}
	return nil
}

func quoteSQLiteString(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func createSQLiteSnapshot(store *Store, backupDir, prefix string) (string, error) {
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return "", fmt.Errorf("创建备份目录失败: %w", err)
	}
	path := filepath.Join(backupDir, prefix+"-"+time.Now().UTC().Format("20060102T150405.000000000Z")+".db")
	if _, err := os.Stat(path); err == nil {
		return "", fmt.Errorf("备份文件已存在")
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if _, err := store.db.Exec("PRAGMA wal_checkpoint(FULL)"); err != nil {
		return "", fmt.Errorf("SQLite WAL checkpoint 失败: %w", err)
	}
	if _, err := store.db.Exec("VACUUM INTO " + quoteSQLiteString(path)); err != nil {
		return "", fmt.Errorf("创建一致性数据库快照失败: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	// Make the snapshot contents and its directory entry durable before
	// reporting a successful backup or using it as a pre-restore safety copy.
	snapshot, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("打开数据库快照以同步失败: %w", err)
	}
	syncErr := snapshot.Sync()
	closeErr := snapshot.Close()
	if syncErr != nil || closeErr != nil {
		_ = os.Remove(path)
		if syncErr != nil {
			return "", fmt.Errorf("同步数据库快照失败: %w", syncErr)
		}
		return "", fmt.Errorf("关闭数据库快照失败: %w", closeErr)
	}
	if err := syncDirectory(backupDir); err != nil {
		_ = os.Remove(path)
		_ = syncDirectory(backupDir)
		return "", fmt.Errorf("同步数据库备份目录失败: %w", err)
	}
	return path, nil
}

func restoreDatabase(store *Store, backupDir, uploadedPath string) (string, error) {
	restoreMu.Lock()
	defer restoreMu.Unlock()

	if err := validateBackupDatabase(uploadedPath); err != nil {
		return "", err
	}
	backupPath, err := createSQLiteSnapshot(store, backupDir, "pre-restore")
	if err != nil {
		return "", err
	}

	attachSQL := "ATTACH DATABASE " + quoteSQLiteString(uploadedPath) + " AS restore_db"
	if _, err := store.db.Exec(attachSQL); err != nil {
		return backupPath, fmt.Errorf("挂载待恢复数据库失败: %w", err)
	}
	defer store.db.Exec("DETACH DATABASE restore_db")

	tx, err := store.db.Begin()
	if err != nil {
		return backupPath, fmt.Errorf("开始恢复事务失败: %w", err)
	}
	rollback := func(cause error) (string, error) {
		_ = tx.Rollback()
		return backupPath, cause
	}
	statements := []string{
		"DELETE FROM main.users",
		"INSERT INTO main.users (id,username,password_hash,role,enabled) SELECT id,username,password_hash,role,enabled FROM restore_db.users",
		"DELETE FROM main.proxies",
		"INSERT INTO main.proxies (id,name,mode,type,server,port,source_cidr,config_json,enabled) SELECT id,name,mode,type,server,port,source_cidr,config_json,enabled FROM restore_db.proxies",
		"DELETE FROM main.settings",
		"INSERT INTO main.settings (key,value) SELECT key,value FROM restore_db.settings",
	}
	for _, statement := range statements {
		if _, err := tx.Exec(statement); err != nil {
			return rollback(fmt.Errorf("恢复数据库事务失败: %w", err))
		}
	}
	if err := tx.Commit(); err != nil {
		return backupPath, fmt.Errorf("提交数据库恢复事务失败: %w", err)
	}
	var integrity string
	if err := store.db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		if err == nil {
			err = fmt.Errorf("integrity_check returned %q", integrity)
		}
		return backupPath, fmt.Errorf("恢复后完整性检查失败（恢复前备份已保留）: %w", err)
	}
	return backupPath, nil
}

func (a *App) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRestoreUpload+(1<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeErr(w, http.StatusRequestEntityTooLarge, "备份文件超过 128 MiB 限制")
			return
		}
		writeErr(w, http.StatusBadRequest, "上传失败：请使用 multipart/form-data")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "上传失败：缺少备份文件")
		return
	}
	defer file.Close()

	tmp, err := os.CreateTemp(filepath.Dir(a.cfg.DBPath), ".s5m-restore-*.db")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "无法创建临时恢复文件")
		return
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		writeErr(w, http.StatusInternalServerError, "无法设置临时文件权限")
		return
	}
	n, copyErr := io.Copy(tmp, io.LimitReader(file, maxRestoreUpload+1))
	if copyErr != nil {
		tmp.Close()
		writeErr(w, http.StatusBadRequest, "读取备份文件失败")
		return
	}
	if n > maxRestoreUpload {
		tmp.Close()
		writeErr(w, http.StatusRequestEntityTooLarge, "备份文件超过 128 MiB 限制")
		return
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		writeErr(w, http.StatusInternalServerError, "写入临时备份文件失败")
		return
	}
	if err := tmp.Close(); err != nil {
		writeErr(w, http.StatusInternalServerError, "关闭临时备份文件失败")
		return
	}
	if err := validateBackupDatabase(tmpPath); err != nil {
		writeErr(w, http.StatusBadRequest, "备份文件无效："+err.Error())
		return
	}
	backupPath, err := restoreDatabase(a.store, a.cfg.BackupDir, tmpPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "恢复失败；恢复前备份保存在 "+filepath.Base(backupPath)+"："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"message": "数据库已通过完整性校验并在事务中恢复；恢复前备份已保存为 " + filepath.Base(backupPath),
	})
}
