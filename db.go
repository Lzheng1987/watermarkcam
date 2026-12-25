package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"time"

	_ "modernc.org/sqlite"
)

// Photo 是水印照片的元数据记录
type Photo struct {
	ID                string  `json:"id"`
	FileName          string  `json:"fileName"`
	ThumbName         string  `json:"thumbName"`
	Width             int     `json:"width"`
	Height            int     `json:"height"`
	Sha256            string  `json:"sha256"`
	PHash             string  `json:"phash"`
	ShotAt            string  `json:"shotAt"`
	Latitude          float64 `json:"latitude"`
	Longitude         float64 `json:"longitude"`
	LocationText      string  `json:"locationText"`
	DeviceInfo        string  `json:"deviceInfo"`
	WatermarkSettings string  `json:"watermarkSettings"`
	StegoData         string  `json:"stegoData"`
	CreatedAt         string  `json:"createdAt"`
}

var db *sql.DB

func initDB(path string) error {
	var err error
	db, err = sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	// 单写多读
	db.SetMaxOpenConns(1)

	schema := `
CREATE TABLE IF NOT EXISTS photos (
	id                 TEXT PRIMARY KEY,
	file_name          TEXT NOT NULL,
	thumb_name         TEXT NOT NULL,
	width              INTEGER DEFAULT 0,
	height             INTEGER DEFAULT 0,
	sha256             TEXT NOT NULL,
	phash              TEXT NOT NULL DEFAULT '',
	shot_at            TEXT NOT NULL DEFAULT '',
	latitude           REAL DEFAULT 0,
	longitude          REAL DEFAULT 0,
	location_text      TEXT NOT NULL DEFAULT '',
	device_info        TEXT NOT NULL DEFAULT '',
	watermark_settings TEXT NOT NULL DEFAULT '',
	stego_data         TEXT NOT NULL DEFAULT '',
	created_at         TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_photos_created_at ON photos(created_at DESC);
CREATE TABLE IF NOT EXISTS verify_logs (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	photo_id   TEXT NOT NULL DEFAULT '',
	file_name  TEXT NOT NULL DEFAULT '',
	result     TEXT NOT NULL DEFAULT '',
	detail     TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
`
	if _, err = db.Exec(schema); err != nil {
		return fmt.Errorf("初始化数据库失败: %w", err)
	}
	return nil
}

// insertPhoto 写入照片记录
func insertPhoto(p *Photo) error {
	_, err := db.Exec(`INSERT INTO photos
		(id, file_name, thumb_name, width, height, sha256, phash, shot_at,
		 latitude, longitude, location_text, device_info, watermark_settings, stego_data, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.ID, p.FileName, p.ThumbName, p.Width, p.Height, p.Sha256, p.PHash, p.ShotAt,
		p.Latitude, p.Longitude, p.LocationText, p.DeviceInfo, p.WatermarkSettings, p.StegoData, p.CreatedAt)
	return err
}

// listPhotos 分页查询照片列表
func listPhotos(page, pageSize int) ([]Photo, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	var total int64
	if err := db.QueryRow(`SELECT COUNT(*) FROM photos`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := db.Query(`SELECT id, file_name, thumb_name, width, height, sha256, phash,
		shot_at, latitude, longitude, location_text, device_info, watermark_settings, stego_data, created_at
		FROM photos ORDER BY created_at DESC LIMIT ? OFFSET ?`, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	list := make([]Photo, 0, pageSize)
	for rows.Next() {
		var p Photo
		if err := rows.Scan(&p.ID, &p.FileName, &p.ThumbName, &p.Width, &p.Height, &p.Sha256, &p.PHash,
			&p.ShotAt, &p.Latitude, &p.Longitude, &p.LocationText, &p.DeviceInfo,
			&p.WatermarkSettings, &p.StegoData, &p.CreatedAt); err != nil {
			return nil, 0, err
		}
		list = append(list, p)
	}
	return list, total, rows.Err()
}

// getPhotoByID 查询单张照片
func getPhotoByID(id string) (*Photo, error) {
	row := db.QueryRow(`SELECT id, file_name, thumb_name, width, height, sha256, phash,
		shot_at, latitude, longitude, location_text, device_info, watermark_settings, stego_data, created_at
		FROM photos WHERE id = ?`, id)
	var p Photo
	if err := row.Scan(&p.ID, &p.FileName, &p.ThumbName, &p.Width, &p.Height, &p.Sha256, &p.PHash,
		&p.ShotAt, &p.Latitude, &p.Longitude, &p.LocationText, &p.DeviceInfo,
		&p.WatermarkSettings, &p.StegoData, &p.CreatedAt); err != nil {
		return nil, err
	}
	return &p, nil
}

// deletePhoto 删除照片记录，返回文件列表供物理删除
func deletePhoto(id string) ([]string, error) {
	p, err := getPhotoByID(id)
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(`DELETE FROM photos WHERE id = ?`, id)
	if err != nil {
		return nil, err
	}
	return []string{p.FileName, p.ThumbName}, nil
}

// insertVerifyLog 记录验真日志
func insertVerifyLog(photoID, fileName, result, detail string) {
	_, err := db.Exec(`INSERT INTO verify_logs (photo_id, file_name, result, detail, created_at)
		VALUES (?,?,?,?,?)`, photoID, fileName, result, detail, time.Now().Format(time.RFC3339))
	if err != nil {
		log.Printf("[warn] 写入验真日志失败: %v", err)
	}
}

// getStats 统计信息
func getStats() map[string]any {
	var total, today int64
	_ = db.QueryRow(`SELECT COUNT(*) FROM photos`).Scan(&total)
	dayStart := time.Now().Format("2006-01-02")
	_ = db.QueryRow(`SELECT COUNT(*) FROM photos WHERE created_at LIKE ?`, dayStart+"%").Scan(&today)
	var verifyTotal int64
	_ = db.QueryRow(`SELECT COUNT(*) FROM verify_logs`).Scan(&verifyTotal)
	return map[string]any{
		"totalPhotos": total,
		"todayPhotos": today,
		"totalVerifies": verifyTotal,
		"appName":    AppName,
		"appVersion": AppVersion,
	}
}

// marshalJSON 辅助：把任意结构转为 JSON 字符串
func marshalJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}
