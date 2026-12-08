package app

import (
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const maxFileSize = 20 * 1024 * 1024

//go:embed openapi.yaml
var openAPISpec []byte

type Server struct {
	db     *pgxpool.Pool
	config Config
	mux    *http.ServeMux
}

type User struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
}

type Folder struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	ParentID  *string   `json:"parent_id"`
	CreatedAt time.Time `json:"created_at"`
}

type StoredFile struct {
	ID         string    `json:"id"`
	Filename   string    `json:"filename"`
	Size       int64     `json:"size"`
	MIMEType   string    `json:"mime_type"`
	FolderID   *string   `json:"folder_id"`
	IsPublic   bool      `json:"is_public"`
	UploadedAt time.Time `json:"uploaded_at"`
	OwnerName  *string   `json:"owner_name,omitempty"`
	StorageKey string    `json:"-"`
}

type apiError struct {
	Detail string `json:"detail"`
}

type authenticatedHandler func(http.ResponseWriter, *http.Request, User)

func NewServer(db *pgxpool.Pool, config Config) *Server {
	s := &Server{db: db, config: config, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && origin == s.config.CORSOrigin {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			w.Header().Add("Vary", "Origin")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		s.mux.ServeHTTP(w, r)
	})
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /openapi.yaml", s.openAPISpec)
	s.mux.HandleFunc("GET /docs", s.docs)
	s.mux.HandleFunc("GET /api/health", s.health)
	s.mux.HandleFunc("GET /api/me", s.protect(s.currentUser))
	s.mux.HandleFunc("POST /api/auth/register", s.register)
	s.mux.HandleFunc("POST /api/auth/login", s.login)
	s.mux.HandleFunc("GET /api/folders", s.protect(s.listFolders))
	s.mux.HandleFunc("POST /api/folders", s.protect(s.createFolder))
	s.mux.HandleFunc("DELETE /api/folders/{folder_id}", s.protect(s.deleteFolder))
	s.mux.HandleFunc("GET /api/files/public", s.protect(s.listPublicFiles))
	s.mux.HandleFunc("GET /api/files/mine", s.protect(s.listMyFiles))
	s.mux.HandleFunc("POST /api/files", s.protect(s.uploadFile))
	s.mux.HandleFunc("GET /api/files/{file_id}/content", s.protect(s.fileContent))
	s.mux.HandleFunc("PATCH /api/files/{file_id}/visibility", s.protect(s.updateVisibility))
	s.mux.HandleFunc("DELETE /api/files/{file_id}", s.protect(s.deleteFile))
}

func (s *Server) openAPISpec(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(openAPISpec); err != nil {
		log.Printf("write OpenAPI document: %v", err)
	}
}

func (s *Server) docs(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Secure File Hosting API</title><body><main><h1>Secure File Hosting API</h1><p>OpenAPI contract: <a href="/openapi.yaml">openapi.yaml</a></p><p>Use the React frontend or an OpenAPI viewer to explore the API schema.</p></main></body></html>`)
}

func (s *Server) protect(next authenticatedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, err := parseBearer(r.Header.Get("Authorization"))
		if err != nil {
			writeError(w, http.StatusUnauthorized, "A valid bearer token is required.")
			return
		}
		userID, err := verifyToken(token, s.config.JWTSecret, time.Now())
		if err != nil {
			writeError(w, http.StatusUnauthorized, "A valid bearer token is required.")
			return
		}
		user, err := s.findUser(r, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusUnauthorized, "A valid bearer token is required.")
			return
		}
		if err != nil {
			log.Printf("load authenticated user: %v", err)
			writeError(w, http.StatusInternalServerError, "Internal server error.")
			return
		}
		next(w, r, user)
	}
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := requestContext(r)
	defer cancel()
	if err := s.db.Ping(ctx); err != nil {
		writeError(w, http.StatusServiceUnavailable, "Database unavailable.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) currentUser(w http.ResponseWriter, _ *http.Request, user User) {
	writeJSON(w, http.StatusOK, user)
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	input.Username = strings.TrimSpace(input.Username)
	input.Email = strings.ToLower(strings.TrimSpace(input.Email))
	if input.Username == "" || len(input.Username) > 100 || !validEmail(input.Email) ||
		len(input.Password) < 6 || len(input.Password) > 128 {
		writeError(w, http.StatusBadRequest, "Enter a username, valid email, and password of 6 to 128 characters.")
		return
	}
	passwordHash, err := hashPassword(input.Password)
	if err != nil {
		log.Printf("hash password: %v", err)
		writeError(w, http.StatusInternalServerError, "Could not create account.")
		return
	}
	id, err := newID()
	if err != nil {
		log.Printf("generate user id: %v", err)
		writeError(w, http.StatusInternalServerError, "Could not create account.")
		return
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	_, err = s.db.Exec(ctx,
		"INSERT INTO users (id, username, email, password_hash) VALUES ($1, $2, $3, $4)",
		id, input.Username, input.Email, passwordHash,
	)
	if err != nil {
		if isUniqueViolation(err) {
			writeError(w, http.StatusConflict, "The email is already registered.")
			return
		}
		log.Printf("insert user: %v", err)
		writeError(w, http.StatusInternalServerError, "Could not create account.")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"message": "Registration successful. You can now log in."})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(input.Email))
	if !validEmail(email) || input.Password == "" || len(input.Password) > 128 {
		writeError(w, http.StatusUnauthorized, "Invalid email or password.")
		return
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	var user User
	var passwordHash string
	err := s.db.QueryRow(ctx,
		"SELECT id::text, username, email, password_hash FROM users WHERE email = $1",
		email,
	).Scan(&user.ID, &user.Username, &user.Email, &passwordHash)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !verifyPassword(input.Password, passwordHash)) {
		writeError(w, http.StatusUnauthorized, "Invalid email or password.")
		return
	}
	if err != nil {
		log.Printf("load login user: %v", err)
		writeError(w, http.StatusInternalServerError, "Could not sign in.")
		return
	}
	token, err := signToken(user.ID, s.config.JWTSecret, time.Now())
	if err != nil {
		log.Printf("sign access token: %v", err)
		writeError(w, http.StatusInternalServerError, "Could not sign in.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": token,
		"token_type":   "bearer",
		"user":         user,
	})
}

func (s *Server) listFolders(w http.ResponseWriter, r *http.Request, user User) {
	ctx, cancel := requestContext(r)
	defer cancel()
	rows, err := s.db.Query(ctx, `
		SELECT id::text, name, parent_id::text, created_at
		FROM folders WHERE owner_id = $1 ORDER BY name, created_at
	`, user.ID)
	if err != nil {
		s.internalError(w, "list folders", err)
		return
	}
	defer rows.Close()
	folders := make([]Folder, 0)
	for rows.Next() {
		var folder Folder
		var parent sql.NullString
		if err := rows.Scan(&folder.ID, &folder.Name, &parent, &folder.CreatedAt); err != nil {
			s.internalError(w, "read folders", err)
			return
		}
		if parent.Valid {
			folder.ParentID = &parent.String
		}
		folders = append(folders, folder)
	}
	if err := rows.Err(); err != nil {
		s.internalError(w, "iterate folders", err)
		return
	}
	writeJSON(w, http.StatusOK, folders)
}

func (s *Server) createFolder(w http.ResponseWriter, r *http.Request, user User) {
	var input struct {
		Name     string  `json:"name"`
		ParentID *string `json:"parent_id"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || len(input.Name) > 100 {
		writeError(w, http.StatusBadRequest, "Folder name must contain 1 to 100 characters.")
		return
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	if input.ParentID != nil {
		var exists bool
		err := s.db.QueryRow(ctx,
			"SELECT EXISTS (SELECT 1 FROM folders WHERE id = $1 AND owner_id = $2)",
			*input.ParentID, user.ID,
		).Scan(&exists)
		if err != nil {
			s.internalError(w, "check parent folder", err)
			return
		}
		if !exists {
			writeError(w, http.StatusNotFound, "Folder not found.")
			return
		}
	}
	id, err := newID()
	if err != nil {
		s.internalError(w, "generate folder id", err)
		return
	}
	var folder Folder
	err = s.db.QueryRow(ctx, `
		INSERT INTO folders (id, name, owner_id, parent_id)
		VALUES ($1, $2, $3, $4)
		RETURNING id::text, name, parent_id::text, created_at
	`, id, input.Name, user.ID, input.ParentID).Scan(
		&folder.ID, &folder.Name, &folder.ParentID, &folder.CreatedAt,
	)
	if err != nil {
		s.internalError(w, "create folder", err)
		return
	}
	writeJSON(w, http.StatusCreated, folder)
}

func (s *Server) deleteFolder(w http.ResponseWriter, r *http.Request, user User) {
	ctx, cancel := requestContext(r)
	defer cancel()
	tag, err := s.db.Exec(ctx, `
		DELETE FROM folders
		WHERE id = $1 AND owner_id = $2
		  AND NOT EXISTS (SELECT 1 FROM folders child WHERE child.parent_id = folders.id)
		  AND NOT EXISTS (SELECT 1 FROM files WHERE files.folder_id = folders.id)
	`, r.PathValue("folder_id"), user.ID)
	if err != nil {
		s.internalError(w, "delete folder", err)
		return
	}
	if tag.RowsAffected() == 0 {
		var owned bool
		err := s.db.QueryRow(ctx,
			"SELECT EXISTS (SELECT 1 FROM folders WHERE id = $1 AND owner_id = $2)",
			r.PathValue("folder_id"), user.ID,
		).Scan(&owned)
		if err != nil {
			s.internalError(w, "check folder", err)
			return
		}
		if !owned {
			writeError(w, http.StatusNotFound, "Folder not found.")
			return
		}
		writeError(w, http.StatusConflict, "Move or delete folder contents first.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "Folder deleted."})
}

func (s *Server) listPublicFiles(w http.ResponseWriter, r *http.Request, _ User) {
	s.listFiles(w, r, "public")
}

func (s *Server) listMyFiles(w http.ResponseWriter, r *http.Request, user User) {
	s.listFiles(w, r, user.ID)
}

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request, ownerID string) {
	ctx, cancel := requestContext(r)
	defer cancel()
	query := `
		SELECT f.id::text, f.filename, f.size, f.mime_type, f.folder_id::text,
		       f.is_public, f.uploaded_at, u.username
		FROM files f JOIN users u ON u.id = f.owner_id
	`
	var rows pgx.Rows
	var err error
	if ownerID == "public" {
		rows, err = s.db.Query(ctx, query+" WHERE f.is_public = TRUE ORDER BY f.uploaded_at DESC")
	} else {
		rows, err = s.db.Query(ctx, query+" WHERE f.owner_id = $1 ORDER BY f.uploaded_at DESC", ownerID)
	}
	if err != nil {
		s.internalError(w, "list files", err)
		return
	}
	defer rows.Close()
	files := make([]StoredFile, 0)
	for rows.Next() {
		var file StoredFile
		var folderID sql.NullString
		var ownerName string
		if err := rows.Scan(&file.ID, &file.Filename, &file.Size, &file.MIMEType, &folderID,
			&file.IsPublic, &file.UploadedAt, &ownerName); err != nil {
			s.internalError(w, "read files", err)
			return
		}
		if folderID.Valid {
			file.FolderID = &folderID.String
		}
		if ownerID == "public" {
			file.OwnerName = &ownerName
		}
		files = append(files, file)
	}
	if err := rows.Err(); err != nil {
		s.internalError(w, "iterate files", err)
		return
	}
	writeJSON(w, http.StatusOK, files)
}

func (s *Server) uploadFile(w http.ResponseWriter, r *http.Request, user User) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFileSize+1024*1024)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			writeError(w, http.StatusRequestEntityTooLarge, "Maximum upload size is 20 MB.")
		} else {
			writeError(w, http.StatusBadRequest, "Invalid multipart upload.")
		}
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "No file provided.")
		return
	}
	defer file.Close()

	filename := filepath.Base(strings.ReplaceAll(header.Filename, "\\", "/"))
	if filename == "" || len([]byte(filename)) > 255 {
		writeError(w, http.StatusBadRequest, "Invalid filename.")
		return
	}
	extension := strings.ToLower(filepath.Ext(filename))
	expectedMIME := map[string]string{
		".pdf": "application/pdf", ".mp4": "video/mp4",
		".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png",
	}[extension]
	if expectedMIME == "" {
		writeError(w, http.StatusBadRequest, "Unsupported file type.")
		return
	}
	folderID := r.FormValue("folder_id")
	if folderID != "" {
		var exists bool
		err := s.db.QueryRow(r.Context(),
			"SELECT EXISTS (SELECT 1 FROM folders WHERE id = $1 AND owner_id = $2)",
			folderID, user.ID,
		).Scan(&exists)
		if err != nil {
			s.internalError(w, "check upload folder", err)
			return
		}
		if !exists {
			writeError(w, http.StatusNotFound, "Folder not found.")
			return
		}
	}

	content, err := io.ReadAll(io.LimitReader(file, maxFileSize+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Could not read uploaded file.")
		return
	}
	if len(content) > maxFileSize {
		writeError(w, http.StatusRequestEntityTooLarge, "Maximum upload size is 20 MB.")
		return
	}
	detectedMIME := detectMIME(content)
	if detectedMIME != expectedMIME {
		writeError(w, http.StatusBadRequest, "File content does not match its type.")
		return
	}
	if declared := header.Header.Get("Content-Type"); declared != "" {
		declaredMIME, _, err := mime.ParseMediaType(declared)
		if err != nil || (declaredMIME != "application/octet-stream" && declaredMIME != detectedMIME) {
			writeError(w, http.StatusBadRequest, "Declared content type does not match the file.")
			return
		}
	}

	id, err := newID()
	if err != nil {
		s.internalError(w, "generate file id", err)
		return
	}
	randomKey := make([]byte, 16)
	if _, err := rand.Read(randomKey); err != nil {
		s.internalError(w, "generate storage key", err)
		return
	}
	storageKey := hex.EncodeToString(randomKey) + extension
	if err := os.MkdirAll(s.config.UploadDir, 0700); err != nil {
		s.internalError(w, "create private upload directory", err)
		return
	}
	destination := filepath.Join(s.config.UploadDir, storageKey)
	if err := os.WriteFile(destination, content, 0600); err != nil {
		s.internalError(w, "store uploaded file", err)
		return
	}
	isPublic, err := parseBoolForm(r.FormValue("is_public"))
	if err != nil {
		_ = os.Remove(destination)
		writeError(w, http.StatusBadRequest, "is_public must be true or false.")
		return
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	var folderValue any
	if folderID != "" {
		folderValue = folderID
	}
	var stored StoredFile
	err = s.db.QueryRow(ctx, `
		INSERT INTO files (id, filename, size, mime_type, storage_key, is_public, owner_id, folder_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id::text, filename, size, mime_type, folder_id::text, is_public, uploaded_at
	`, id, filename, len(content), detectedMIME, storageKey, isPublic, user.ID, folderValue).Scan(
		&stored.ID, &stored.Filename, &stored.Size, &stored.MIMEType, &stored.FolderID,
		&stored.IsPublic, &stored.UploadedAt,
	)
	if err != nil {
		_ = os.Remove(destination)
		s.internalError(w, "save uploaded file metadata", err)
		return
	}
	writeJSON(w, http.StatusCreated, stored)
}

func (s *Server) fileContent(w http.ResponseWriter, r *http.Request, user User) {
	ctx, cancel := requestContext(r)
	defer cancel()
	var stored StoredFile
	var ownerID string
	err := s.db.QueryRow(ctx, `
		SELECT id::text, filename, size, mime_type, storage_key, is_public, owner_id::text
		FROM files WHERE id = $1
	`, r.PathValue("file_id")).Scan(
		&stored.ID, &stored.Filename, &stored.Size, &stored.MIMEType, &stored.StorageKey,
		&stored.IsPublic, &ownerID,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "File not found.")
			return
		}
		s.internalError(w, "load file", err)
		return
	}
	if !stored.IsPublic && ownerID != user.ID {
		writeError(w, http.StatusNotFound, "File not found.")
		return
	}
	path := filepath.Join(s.config.UploadDir, filepath.Base(stored.StorageKey))
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "File not found.")
			return
		}
		s.internalError(w, "open stored file", err)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", stored.MIMEType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", encodeFilename(stored.Filename)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, stored.Filename, time.Time{}, file)
}

func (s *Server) updateVisibility(w http.ResponseWriter, r *http.Request, user User) {
	var input struct {
		IsPublic *bool `json:"is_public"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if input.IsPublic == nil {
		writeError(w, http.StatusBadRequest, "is_public is required.")
		return
	}
	ctx, cancel := requestContext(r)
	defer cancel()
	var stored StoredFile
	err := s.db.QueryRow(ctx, `
		UPDATE files SET is_public = $1 WHERE id = $2 AND owner_id = $3
		RETURNING id::text, filename, size, mime_type, folder_id::text, is_public, uploaded_at
	`, *input.IsPublic, r.PathValue("file_id"), user.ID).Scan(
		&stored.ID, &stored.Filename, &stored.Size, &stored.MIMEType, &stored.FolderID,
		&stored.IsPublic, &stored.UploadedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "File not found or not yours.")
		return
	}
	if err != nil {
		s.internalError(w, "update file visibility", err)
		return
	}
	writeJSON(w, http.StatusOK, stored)
}

func (s *Server) deleteFile(w http.ResponseWriter, r *http.Request, user User) {
	ctx, cancel := requestContext(r)
	defer cancel()
	var storageKey string
	err := s.db.QueryRow(ctx,
		"SELECT storage_key FROM files WHERE id = $1 AND owner_id = $2",
		r.PathValue("file_id"), user.ID,
	).Scan(&storageKey)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "File not found or not yours.")
		return
	}
	if err != nil {
		s.internalError(w, "load file for deletion", err)
		return
	}
	if err := os.Remove(filepath.Join(s.config.UploadDir, filepath.Base(storageKey))); err != nil &&
		!errors.Is(err, os.ErrNotExist) {
		s.internalError(w, "remove stored file", err)
		return
	}
	tag, err := s.db.Exec(ctx, "DELETE FROM files WHERE id = $1 AND owner_id = $2", r.PathValue("file_id"), user.ID)
	if err != nil {
		s.internalError(w, "delete file metadata", err)
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "File not found or not yours.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "File deleted."})
}

func (s *Server) findUser(r *http.Request, id string) (User, error) {
	ctx, cancel := requestContext(r)
	defer cancel()
	var user User
	err := s.db.QueryRow(ctx,
		"SELECT id::text, username, email FROM users WHERE id = $1", id,
	).Scan(&user.ID, &user.Username, &user.Email)
	return user, err
}

func (s *Server) internalError(w http.ResponseWriter, operation string, err error) {
	log.Printf("%s: %v", operation, err)
	writeError(w, http.StatusInternalServerError, "Internal server error.")
}

func requestContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 10*time.Second)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, destination any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON request.")
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "Request must contain one JSON value.")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("encode JSON response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, apiError{Detail: detail})
}

func validEmail(email string) bool {
	if len(email) > 320 || strings.Count(email, "@") != 1 {
		return false
	}
	parts := strings.SplitN(email, "@", 2)
	return parts[0] != "" && strings.Contains(parts[1], ".") && !strings.ContainsAny(email, " \t\r\n")
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func parseBoolForm(value string) (bool, error) {
	if value == "" || value == "false" {
		return false, nil
	}
	if value == "true" {
		return true, nil
	}
	return false, errors.New("invalid boolean")
}

func detectMIME(content []byte) string {
	if len(content) >= 8 && string(content[:8]) == "\x89PNG\r\n\x1a\n" {
		return "image/png"
	}
	if len(content) >= 3 && content[0] == 0xff && content[1] == 0xd8 && content[2] == 0xff {
		return "image/jpeg"
	}
	if len(content) >= 5 && string(content[:5]) == "%PDF-" {
		return "application/pdf"
	}
	if len(content) >= 12 && string(content[4:8]) == "ftyp" {
		return "video/mp4"
	}
	return "application/octet-stream"
}

func encodeFilename(filename string) string {
	const hex = "0123456789ABCDEF"
	var encoded strings.Builder
	for _, b := range []byte(filename) {
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') ||
			(b >= '0' && b <= '9') || strings.ContainsRune("!#$&+-.^_`|~", rune(b)) {
			encoded.WriteByte(b)
		} else {
			encoded.WriteByte('%')
			encoded.WriteByte(hex[b>>4])
			encoded.WriteByte(hex[b&0x0f])
		}
	}
	return encoded.String()
}
