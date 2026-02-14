package storage

import (
	"database/sql"
	"fmt"
)

type URLStorage struct {
	db *sql.DB
}

func NewURLStorage(db *sql.DB) *URLStorage {
	return &URLStorage{db: db}
}

func (s *URLStorage) Init() error {
	query := `
		CREATE TABLE IF NOT EXISTS urls (
			keyword TEXT PRIMARY KEY,
			original_url TEXT NOT NULL,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		)
	`
	_, err := s.db.Exec(query)
	return err
}

func (s *URLStorage) Store(keyword, originalURL string) error {
	// Check if keyword already exists
	var exists bool
	err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM urls WHERE keyword = ?)", keyword).Scan(&exists)
	if err != nil {
		return fmt.Errorf("failed to check keyword existence: %w", err)
	}
	if exists {
		return fmt.Errorf("keyword already exists: %s", keyword)
	}

	// Insert new URL
	_, err = s.db.Exec(
		"INSERT INTO urls (keyword, original_url) VALUES (?, ?)",
		keyword,
		originalURL,
	)
	if err != nil {
		return fmt.Errorf("failed to store URL: %w", err)
	}

	return nil
}

func (s *URLStorage) Get(keyword string) (string, error) {
	var url string
	err := s.db.QueryRow(
		"SELECT original_url FROM urls WHERE keyword = ?",
		keyword,
	).Scan(&url)

	if err == sql.ErrNoRows {
		return "", fmt.Errorf("URL not found for keyword: %s", keyword)
	}
	if err != nil {
		return "", fmt.Errorf("failed to get URL: %w", err)
	}

	return url, nil
}

func (s *URLStorage) Delete(keyword string) error {
	result, err := s.db.Exec(
		"DELETE FROM urls WHERE keyword = ?",
		keyword,
	)
	if err != nil {
		return fmt.Errorf("failed to delete URL: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rowsAffected == 0 {
		return fmt.Errorf("URL not found for keyword: %s", keyword)
	}

	return nil
}

func (s *URLStorage) GetByURL(originalURL string) (string, error) {
	var keyword string
	err := s.db.QueryRow(
		"SELECT keyword FROM urls WHERE original_url = ?",
		originalURL,
	).Scan(&keyword)

	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("failed to get keyword by URL: %w", err)
	}

	return keyword, nil
}

func (s *URLStorage) Close() error {
	return s.db.Close()
}
