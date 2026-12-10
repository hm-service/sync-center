// Package db 封装元数据库：设备绑定与标签。SQL 只出现在本包。
package db

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"

	"sync-center/server/core"
)

const metaFile = "meta.db"

const schema = `
CREATE TABLE IF NOT EXISTS device (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  device_id TEXT NOT NULL UNIQUE,
  pubkey TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS tag (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  namespace TEXT NOT NULL,
  device_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  tag TEXT NOT NULL,
  UNIQUE (namespace, device_id, tag),
  UNIQUE (namespace, device_id, seq)
);`

// Device 是设备标识与它绑定的公钥。
type Device struct {
	DeviceID string
	PubKey   string
}

// DB 是元数据库句柄。
type DB struct {
	conn *sql.DB
}

// Open 打开元数据库并建表；文件只对属主可读。
func Open(dir string) (*DB, error) {
	path := filepath.Join(dir, metaFile)
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=busy_timeout(5000)", path)
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open meta: %w", err)
	}
	conn.SetMaxOpenConns(1)
	if _, err := conn.Exec(schema); err != nil {
		conn.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	// 旧库的表没有 seq 唯一约束；补索引后每条快照只保留一个标签。
	if _, err := conn.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS tag_lane_seq ON tag(namespace, device_id, seq)`); err != nil {
		conn.Close()
		return nil, fmt.Errorf("create tag index: %w", err)
	}
	// 文件在首次 Exec 后才存在。
	if err := os.Chmod(path, 0o600); err != nil {
		conn.Close()
		return nil, fmt.Errorf("tighten meta: %w", err)
	}
	return &DB{conn: conn}, nil
}

// Close 关闭元数据库。
func (d *DB) Close() error { return d.conn.Close() }

// Ping 检查数据库可用。
func (d *DB) Ping() error { return d.conn.Ping() }

// Probe 通过建表与删表验证数据库可写。
func (d *DB) Probe() error {
	tx, err := d.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS __probe (id INTEGER PRIMARY KEY)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DROP TABLE IF EXISTS __probe`); err != nil {
		return err
	}
	return tx.Commit()
}

// Device 返回设备绑定；不存在时第二返回值为 false。
func (d *DB) Device(deviceID string) (Device, bool, error) {
	var device Device
	err := d.conn.QueryRow(`SELECT device_id, pubkey FROM device WHERE device_id = ?`, deviceID).
		Scan(&device.DeviceID, &device.PubKey)
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, false, nil
	}
	if err != nil {
		return Device{}, false, err
	}
	return device, true, nil
}

// BindDevice 在首次写入时把 device_id 绑定到公钥；已绑定则要求一致。
func (d *DB) BindDevice(deviceID, pubkey string) error {
	device, exists, err := d.Device(deviceID)
	if err != nil {
		return err
	}
	if exists {
		if device.PubKey != pubkey {
			return core.ErrDeviceOwned
		}
		return nil
	}
	if _, err := d.conn.Exec(`
		INSERT INTO device (device_id, pubkey) VALUES (?, ?)
		ON CONFLICT(device_id) DO NOTHING`,
		deviceID, pubkey); err != nil {
		return err
	}
	device, exists, err = d.Device(deviceID)
	if err != nil {
		return err
	}
	if !exists || device.PubKey != pubkey {
		return core.ErrDeviceOwned
	}
	return nil
}

// Devices 返回全部设备绑定。
func (d *DB) Devices() ([]Device, error) {
	rows, err := d.conn.Query(`SELECT device_id, pubkey FROM device ORDER BY device_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	devices := make([]Device, 0, 16)
	for rows.Next() {
		var device Device
		if err := rows.Scan(&device.DeviceID, &device.PubKey); err != nil {
			return nil, err
		}
		devices = append(devices, device)
	}
	return devices, rows.Err()
}

// DeviceCount 返回已绑定设备数。
func (d *DB) DeviceCount() (int, error) {
	var count int
	err := d.conn.QueryRow(`SELECT COUNT(*) FROM device`).Scan(&count)
	return count, err
}

// Tags 返回某条车道的标签；一个标签名只指向一个快照。
func (d *DB) Tags(namespace, deviceID string) (map[string]uint64, error) {
	rows, err := d.conn.Query(`SELECT tag, seq FROM tag WHERE namespace = ? AND device_id = ?`, namespace, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tags := make(map[string]uint64)
	for rows.Next() {
		var name string
		var seq uint64
		if err := rows.Scan(&name, &seq); err != nil {
			return nil, err
		}
		tags[name] = seq
	}
	return tags, rows.Err()
}

// AllTags 一次取回全部标签，供车道列表使用。
func (d *DB) AllTags() (map[string]map[string]uint64, error) {
	rows, err := d.conn.Query(`SELECT namespace, device_id, tag, seq FROM tag`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	grouped := make(map[string]map[string]uint64)
	for rows.Next() {
		var namespace, deviceID, name string
		var seq uint64
		if err := rows.Scan(&namespace, &deviceID, &name, &seq); err != nil {
			return nil, err
		}
		ref := namespace + "/" + deviceID
		if grouped[ref] == nil {
			grouped[ref] = make(map[string]uint64)
		}
		grouped[ref][name] = seq
	}
	return grouped, rows.Err()
}

// SetTag 把名字指向快照；该快照原有标签被清掉，每条快照最多一个。
func (d *DB) SetTag(namespace, deviceID, name string, seq uint64) error {
	tx, err := d.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(
		`DELETE FROM tag WHERE namespace = ? AND device_id = ? AND seq = ?`,
		namespace, deviceID, seq); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO tag (namespace, device_id, seq, tag) VALUES (?, ?, ?, ?)
		ON CONFLICT(namespace, device_id, tag) DO UPDATE SET seq = excluded.seq`,
		namespace, deviceID, seq, name); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteTag 删除标签；removed 为 false 表示标签不存在。
func (d *DB) DeleteTag(namespace, deviceID, name string) (bool, error) {
	result, err := d.conn.Exec(`DELETE FROM tag WHERE namespace = ? AND device_id = ? AND tag = ?`,
		namespace, deviceID, name)
	if err != nil {
		return false, err
	}
	removed, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return removed > 0, nil
}
