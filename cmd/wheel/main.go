package main

import (
	cryptorand "crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const sessionCookieName = "wheel_session"

var (
	initialEmployees = []string{
		"Максим Г",
		"Станислав М",
		"Сергей З",
		"Константин З",
		"Артём П",
		"Павел М",
		"Глеб Ш",
		"Юрий К",
		"Динара З",
		"Артем К",
		"Эдуард Ч",
		"Олеся М",
		"Екатерина М",
		"Тимур М",
		"Виталий О",
		"Владимир Л",
		"Денис К",
	}
	errNoEnabledEmployees = errors.New("no enabled employees")
)

type employee struct {
	ID      int64
	Name    string
	Enabled bool
}

type spinRecord struct {
	ID           int64  `json:"id"`
	EmployeeName string `json:"employeeName"`
	CreatedAt    string `json:"createdAt"`
}

type wheelClientData struct {
	EnabledNames []string `json:"enabledNames"`
	LastWinner   string   `json:"lastWinner"`
	TotalSpins   int      `json:"totalSpins"`
}

type app struct {
	passwordHash string
	templates    *template.Template
	mux          *http.ServeMux
	staticDir    string
	db           *sql.DB
}

func main() {
	addr := getEnv("WHEEL_ADDR", ":8080")
	password := os.Getenv("WHEEL_PASSWORD")

	if strings.TrimSpace(password) == "" {
		log.Fatal("WHEEL_PASSWORD is required")
	}

	projectRoot, err := os.Getwd()
	if err != nil {
		log.Fatalf("get working directory: %v", err)
	}

	templatePattern := filepath.Join(projectRoot, "web", "templates", "*.html")
	staticDir := filepath.Join(projectRoot, "web", "static")
	dbPath := getEnv("WHEEL_DB_PATH", filepath.Join(projectRoot, "data", "wheel.db"))

	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		log.Fatalf("create data directory: %v", err)
	}

	funcMap := template.FuncMap{
		"toJSON": func(v any) template.JS {
			b, err := json.Marshal(v)
			if err != nil {
				return template.JS("null")
			}
			return template.JS(b)
		},
	}

	tmpl := template.Must(template.New("").Funcs(funcMap).ParseGlob(templatePattern))

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		log.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := initDB(db); err != nil {
		log.Fatalf("init database: %v", err)
	}

	a := &app{
		passwordHash: sha256Hex(password),
		templates:    tmpl,
		mux:          http.NewServeMux(),
		staticDir:    staticDir,
		db:           db,
	}

	a.routes()

	server := &http.Server{
		Addr:              addr,
		Handler:           a.loggingMiddleware(a.mux),
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Printf("wheel started on %s", addr)
	log.Printf("sqlite database: %s", dbPath)

	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server failed: %v", err)
	}
}

func initDB(db *sql.DB) error {
	schema := `
CREATE TABLE IF NOT EXISTS employees (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL UNIQUE,
	enabled INTEGER NOT NULL DEFAULT 1,
	created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS spins (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	employee_id INTEGER NOT NULL,
	employee_name_snapshot TEXT NOT NULL,
	created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
`
	if _, err := db.Exec(schema); err != nil {
		return err
	}

	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM employees`).Scan(&count); err != nil {
		return err
	}

	if count > 0 {
		return nil
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`INSERT INTO employees (name, enabled) VALUES (?, 1)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, name := range initialEmployees {
		if _, err := stmt.Exec(name); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (a *app) routes() {
	a.mux.HandleFunc("/health", a.handleHealth)
	a.mux.HandleFunc("/login", a.handleLogin)
	a.mux.HandleFunc("/logout", a.handleLogout)
	a.mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir(a.staticDir))))
	a.mux.HandleFunc("/employees/toggle", a.requireAuth(a.handleToggleEmployee))
	a.mux.HandleFunc("/employees/add", a.requireAuth(a.handleAddEmployee))
	a.mux.HandleFunc("/employees/delete", a.requireAuth(a.handleDeleteEmployee))
	a.mux.HandleFunc("/spin", a.requireAuth(a.handleSpin))
	a.mux.HandleFunc("/api/spins", a.requireAuth(a.handleGetSpins))
	a.mux.HandleFunc("/", a.requireAuth(a.handleIndex))
}

func (a *app) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/health" {
		http.NotFound(w, r)
		return
	}

	if err := a.db.Ping(); err != nil {
		http.Error(w, "db not ready", http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func (a *app) handleLogin(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if a.isAuthenticated(r) {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		a.renderLogin(w, "")
	case http.MethodPost:
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}

		password := r.FormValue("password")
		if sha256Hex(password) != a.passwordHash {
			a.renderLogin(w, "Wrong password")
			return
		}

		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieName,
			Value:    a.passwordHash,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   false,
			MaxAge:   86400,
		})

		http.Redirect(w, r, "/", http.StatusSeeOther)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *app) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})

	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (a *app) handleToggleEmployee(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "bad employee id", http.StatusBadRequest)
		return
	}

	if err := a.toggleEmployee(id); err != nil {
		log.Printf("toggle employee %d: %v", id, err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *app) handleAddEmployee(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		http.Error(w, "empty employee name", http.StatusBadRequest)
		return
	}

	if err := a.addEmployee(name); err != nil {
		log.Printf("add employee %q: %v", name, err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *app) handleDeleteEmployee(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "bad employee id", http.StatusBadRequest)
		return
	}

	if err := a.deleteEmployee(id); err != nil {
		log.Printf("delete employee %d: %v", id, err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *app) handleSpin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	selected, err := a.createSpin()
	if err != nil {
		if errors.Is(err, errNoEnabledEmployees) {
			http.Error(w, "no enabled employees", http.StatusBadRequest)
			return
		}
		log.Printf("create spin: %v", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	recentSpins, err := a.listRecentSpins(10)
	if err != nil {
		log.Printf("list recent spins after spin: %v", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	totalSpins, err := a.countTotalSpins()
	if err != nil {
		log.Printf("count total spins after spin: %v", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	mostWinsName, lessWinsName, err := a.getWinStats(totalSpins)
	if err != nil {
		log.Printf("get win stats after spin: %v", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	if wantsJSON(r) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(struct {
			WinnerName   string       `json:"winnerName"`
			RecentSpins  []spinRecord `json:"recentSpins"`
			TotalSpins   int          `json:"totalSpins"`
			MostWinsName string       `json:"mostWinsName"`
			LessWinsName string       `json:"lessWinsName"`
		}{
			WinnerName:   selected.Name,
			RecentSpins:  recentSpins,
			TotalSpins:   totalSpins,
			MostWinsName: mostWinsName,
			LessWinsName: lessWinsName,
		})
		return
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *app) handleGetSpins(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	offset := 0
	limit := 10

	if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 {
			http.Error(w, "bad offset", http.StatusBadRequest)
			return
		}
		offset = value
	}

	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value <= 0 {
			http.Error(w, "bad limit", http.StatusBadRequest)
			return
		}
		if value > 100 {
			value = 100
		}
		limit = value
	}

	spins, err := a.listSpinsPage(limit, offset)
	if err != nil {
		log.Printf("list spins page: %v", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	totalSpins, err := a.countTotalSpins()
	if err != nil {
		log.Printf("count total spins in api: %v", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(struct {
		Spins      []spinRecord `json:"spins"`
		TotalSpins int          `json:"totalSpins"`
		HasMore    bool         `json:"hasMore"`
	}{
		Spins:      spins,
		TotalSpins: totalSpins,
		HasMore:    offset+len(spins) < totalSpins,
	})
}

func wantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

func (a *app) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}

	employees, err := a.listEmployees()
	if err != nil {
		log.Printf("list employees: %v", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	recentSpins, err := a.listRecentSpins(10)
	if err != nil {
		log.Printf("list recent spins: %v", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	totalSpins, err := a.countTotalSpins()
	if err != nil {
		log.Printf("count total spins: %v", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	mostWinsName, lessWinsName, err := a.getWinStats(totalSpins)
	if err != nil {
		log.Printf("get win stats: %v", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	data := struct {
		Now          string
		Employees    []employee
		EnabledCount int
		TotalCount   int
		RecentSpins  []spinRecord
		LastWinner   string
		HasWinner    bool
		TotalSpins   int
		MostWinsName string
		LessWinsName string
		WheelData    wheelClientData
	}{
		Now:          time.Now().Format(time.RFC3339),
		Employees:    employees,
		EnabledCount: countEnabled(employees),
		TotalCount:   len(employees),
		RecentSpins:  recentSpins,
		HasWinner:    len(recentSpins) > 0,
		TotalSpins:   totalSpins,
		MostWinsName: mostWinsName,
		LessWinsName: lessWinsName,
		WheelData: wheelClientData{
			EnabledNames: enabledNamesFromEmployees(employees),
			TotalSpins:   totalSpins,
		},
	}

	if len(recentSpins) > 0 {
		data.LastWinner = recentSpins[0].EmployeeName
		data.WheelData.LastWinner = recentSpins[0].EmployeeName
	}

	if err := a.templates.ExecuteTemplate(w, "index.html", data); err != nil {
		log.Printf("render index: %v", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
	}
}

func (a *app) listEmployees() ([]employee, error) {
	rows, err := a.db.Query(`SELECT id, name, enabled FROM employees ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var employees []employee

	for rows.Next() {
		var e employee
		var enabled int

		if err := rows.Scan(&e.ID, &e.Name, &enabled); err != nil {
			return nil, err
		}

		e.Enabled = enabled == 1
		employees = append(employees, e)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return employees, nil
}

func (a *app) addEmployee(name string) error {
	_, err := a.db.Exec(`
INSERT INTO employees (name, enabled, created_at, updated_at)
VALUES (?, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
`, name)
	return err
}

func (a *app) toggleEmployee(id int64) error {
	_, err := a.db.Exec(`
UPDATE employees
SET enabled = CASE enabled WHEN 1 THEN 0 ELSE 1 END,
    updated_at = CURRENT_TIMESTAMP
WHERE id = ?
`, id)
	return err
}

func (a *app) deleteEmployee(id int64) error {
	_, err := a.db.Exec(`DELETE FROM employees WHERE id = ?`, id)
	return err
}

func (a *app) createSpin() (employee, error) {
	tx, err := a.db.Begin()
	if err != nil {
		return employee{}, err
	}
	defer tx.Rollback()

	selected, err := selectRandomEnabledEmployee(tx)
	if err != nil {
		return employee{}, err
	}

	if _, err := tx.Exec(`
INSERT INTO spins (employee_id, employee_name_snapshot, created_at)
VALUES (?, ?, CURRENT_TIMESTAMP)
`, selected.ID, selected.Name); err != nil {
		return employee{}, err
	}

	if err := tx.Commit(); err != nil {
		return employee{}, err
	}

	return selected, nil
}

func selectRandomEnabledEmployee(tx *sql.Tx) (employee, error) {
	rows, err := tx.Query(`SELECT id, name, enabled FROM employees WHERE enabled = 1 ORDER BY id`)
	if err != nil {
		return employee{}, err
	}
	defer rows.Close()

	var employees []employee

	for rows.Next() {
		var e employee
		var enabled int

		if err := rows.Scan(&e.ID, &e.Name, &enabled); err != nil {
			return employee{}, err
		}

		e.Enabled = enabled == 1
		employees = append(employees, e)
	}

	if err := rows.Err(); err != nil {
		return employee{}, err
	}

	if len(employees) == 0 {
		return employee{}, errNoEnabledEmployees
	}

	n, err := cryptorand.Int(cryptorand.Reader, big.NewInt(int64(len(employees))))
	if err != nil {
		return employee{}, err
	}

	return employees[n.Int64()], nil
}

func (a *app) listRecentSpins(limit int) ([]spinRecord, error) {
	return a.listSpinsPage(limit, 0)
}

func (a *app) listSpinsPage(limit, offset int) ([]spinRecord, error) {
	rows, err := a.db.Query(`
SELECT id, employee_name_snapshot, created_at
FROM spins
ORDER BY id DESC
LIMIT ? OFFSET ?
`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var spins []spinRecord

	for rows.Next() {
		var s spinRecord
		if err := rows.Scan(&s.ID, &s.EmployeeName, &s.CreatedAt); err != nil {
			return nil, err
		}
		spins = append(spins, s)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return spins, nil
}

func (a *app) countTotalSpins() (int, error) {
	var total int
	if err := a.db.QueryRow(`SELECT COUNT(*) FROM spins`).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

func (a *app) getWinStats(totalSpins int) (string, string, error) {
	if totalSpins == 0 {
		return "—", "—", nil
	}

	mostWinsName, err := a.queryLeaderName(`
SELECT e.name
FROM employees e
LEFT JOIN spins s ON s.employee_id = e.id
GROUP BY e.id, e.name
ORDER BY COUNT(s.id) DESC, e.name ASC
LIMIT 1
`)
	if err != nil {
		return "", "", err
	}

	lessWinsName, err := a.queryLeaderName(`
SELECT e.name
FROM employees e
LEFT JOIN spins s ON s.employee_id = e.id
GROUP BY e.id, e.name
ORDER BY COUNT(s.id) ASC, e.name ASC
LIMIT 1
`)
	if err != nil {
		return "", "", err
	}

	return mostWinsName, lessWinsName, nil
}

func (a *app) queryLeaderName(query string) (string, error) {
	var name string
	err := a.db.QueryRow(query).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "—", nil
	}
	if err != nil {
		return "", err
	}
	return name, nil
}

func enabledNamesFromEmployees(employees []employee) []string {
	var names []string
	for _, e := range employees {
		if e.Enabled {
			names = append(names, e.Name)
		}
	}
	return names
}

func countEnabled(employees []employee) int {
	total := 0
	for _, e := range employees {
		if e.Enabled {
			total++
		}
	}
	return total
}

func (a *app) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.isAuthenticated(r) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		next(w, r)
	}
}

func (a *app) isAuthenticated(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return false
	}
	return cookie.Value == a.passwordHash
}

func (a *app) renderLogin(w http.ResponseWriter, errorMessage string) {
	data := struct {
		Error string
	}{
		Error: errorMessage,
	}

	if err := a.templates.ExecuteTemplate(w, "login.html", data); err != nil {
		log.Printf("render login: %v", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
	}
}

func (a *app) loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(start))
	})
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func getEnv(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}
