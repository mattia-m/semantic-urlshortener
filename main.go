package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mattia-m/semantic-urlshortener/pkg/keyword"
	"github.com/mattia-m/semantic-urlshortener/pkg/metadata"
	"github.com/mattia-m/semantic-urlshortener/pkg/storage"

	"github.com/joho/godotenv"
	_ "github.com/mattn/go-sqlite3"
)

const maxKeywordRetries = 3

type ShortenRequest struct {
	URL string `json:"url"`
}

type ShortenResponse struct {
	Keyword string `json:"keyword"`
	URL     string `json:"url"`
}

type URLService struct {
	storage *storage.URLStorage
	keyword *keyword.Generator
	apiKey  string
}

func NewURLService() (*URLService, error) {
	_ = godotenv.Load()

	db, err := sql.Open("sqlite3", "urls.db")
	if err != nil {
		return nil, err
	}

	openaiKey := os.Getenv("OPENAI_API_KEY")
	if openaiKey == "" {
		return nil, fmt.Errorf("OPENAI_API_KEY environment variable is required")
	}

	urlStorage := storage.NewURLStorage(db)
	if err := urlStorage.Init(); err != nil {
		return nil, fmt.Errorf("failed to initialize storage: %w", err)
	}

	keywordGen := keyword.NewGenerator(openaiKey)

	return &URLService{
		storage: urlStorage,
		keyword: keywordGen,
		apiKey:  os.Getenv("API_KEY"),
	}, nil
}

func (s *URLService) authenticate(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.apiKey == "" {
			next(w, r)
			return
		}
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Bearer ") || strings.TrimPrefix(auth, "Bearer ") != s.apiKey {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (s *URLService) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]string{"status": "ok"}); err != nil {
		slog.Error("failed to write health response", "error", err)
	}
}

func (s *URLService) handleShorten(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req ShortenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	parsedURL, err := url.Parse(req.URL)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		http.Error(w, "Invalid URL", http.StatusBadRequest)
		return
	}

	// Check if URL was already shortened
	existingKeyword, err := s.storage.GetByURL(req.URL)
	if err != nil {
		slog.Error("failed to check existing URL", "error", err)
		http.Error(w, "Failed to process URL", http.StatusInternalServerError)
		return
	}
	if existingKeyword != "" {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(ShortenResponse{Keyword: existingKeyword, URL: req.URL}); err != nil {
			slog.Error("failed to write response", "error", err)
		}
		return
	}

	kw, err := s.processURL(r.Context(), req.URL)
	if err != nil {
		slog.Error("error processing URL", "url", req.URL, "error", err)
		http.Error(w, "Failed to process URL", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(ShortenResponse{Keyword: kw, URL: req.URL}); err != nil {
		slog.Error("failed to write response", "error", err)
	}
}

func (s *URLService) handleRedirect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	kw := r.URL.Path[1:] // Remove leading slash

	// Filter out common non-keyword paths
	if kw == "" || kw == "favicon.ico" || kw == "robots.txt" {
		http.NotFound(w, r)
		return
	}

	originalURL, err := s.storage.Get(kw)
	if err != nil {
		http.Error(w, "URL not found", http.StatusNotFound)
		return
	}

	http.Redirect(w, r, originalURL, http.StatusFound)
}

func (s *URLService) processURL(ctx context.Context, inputURL string) (string, error) {
	meta, err := metadata.ExtractFromURL(inputURL)
	if err != nil {
		return "", fmt.Errorf("failed to extract metadata: %w", err)
	}

	var excluded []string
	for range maxKeywordRetries {
		kw, err := s.keyword.GenerateKeyword(ctx, meta.Title, meta.Description, meta.Keywords, excluded)
		if err != nil {
			return "", fmt.Errorf("failed to generate keyword: %w", err)
		}

		if err := s.storage.Store(kw, inputURL); err != nil {
			slog.Warn("keyword collision, retrying", "keyword", kw, "attempt", len(excluded)+1)
			excluded = append(excluded, kw)
			continue
		}

		return kw, nil
	}

	return "", fmt.Errorf("failed to generate unique keyword after %d attempts", maxKeywordRetries)
}

func main() {
	service, err := NewURLService()
	if err != nil {
		slog.Error("failed to initialize service", "error", err)
		os.Exit(1)
	}
	defer service.storage.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("/health", service.handleHealth)
	mux.HandleFunc("/shorten", service.authenticate(service.handleShorten))
	mux.HandleFunc("/", service.handleRedirect)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	srv := &http.Server{
		Addr:    ":" + port,
		Handler: mux,
	}

	// Graceful shutdown
	done := make(chan os.Signal, 1)
	signal.Notify(done, os.Interrupt, syscall.SIGTERM)

	go func() {
		slog.Info("server starting", "port", port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("server failed", "error", err)
			os.Exit(1)
		}
	}()

	<-done
	slog.Info("shutting down server")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		slog.Error("server shutdown failed", "error", err)
	}
}
