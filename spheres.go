package main

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

//go:embed tmpl
var embeddedFS embed.FS

var (
	templates *template.Template

	// Mutex to protect file operations on the shared data directory
	fileMutex sync.Mutex
)

func init() {
	var err error
	tmplFS, _ := fs.Sub(embeddedFS, "tmpl")
	templates, err = template.ParseFS(tmplFS, "view.html")
	if err != nil {
		log.Fatalf("failed to parse embedded templates: %v", err)
	}
}

type Page struct {
	Grey     string `json:"Grey"`
	Cyan     string `json:"Cyan"`
	Blue     string `json:"Blue"`
	Magenta  string `json:"Magenta"`
	Red      string `json:"Red"`
	Yellow   string `json:"Yellow"`
	Green    string `json:"Green"`
	Filename string `json:"Filename"`
}

// View represents one of the seven logical spheres/views.
// Stage 2: This is the foundation for moving away from one-process-per-sphere.
type View struct {
	ID   int
	Page *Page
	mu   sync.Mutex
}

// views holds the 7 logical views. In Stage 2 we move to a single server
// serving all views instead of 7 separate servers.
var views [7]*View

// initViews initializes the seven views (called from main).
func initViews(dataDir string) {
	for i := 0; i < 7; i++ {
		p, _ := loadServerStateForView(i) // new helper
		if p == nil {
			p = &Page{
				Grey:     "Grey",
				Cyan:     "Cyan",
				Blue:     "Blue",
				Magenta:  "Magenta",
				Red:      "Red",
				Yellow:   "Yellow",
				Green:    "Green",
				Filename: "",
			}
		}
		views[i] = &View{ID: i, Page: p}
	}
}

// getView safely returns a view by ID (0-6).
func getView(id int) *View {
	if id < 0 || id > 6 {
		id = 0
	}
	return views[id]
}

func getJSONFiles() ([]string, error) {
	fileMutex.Lock()
	defer fileMutex.Unlock()
	files, err := os.ReadDir("data")
	if err != nil {
		return nil, err
	}
	var jsonFiles []string
	for _, file := range files {
		if !file.IsDir() && strings.HasSuffix(file.Name(), ".json") {
			jsonFiles = append(jsonFiles, file.Name())
		}
	}
	return jsonFiles, nil
}

// resolveDataFilenameCaseInsensitive returns a filename that exists in the data/
// directory matching the requested name in a case-insensitive manner.
// Returns the actual on-disk filename (with original casing) or "" if not found.
func resolveDataFilenameCaseInsensitive(requested string) string {
	if requested == "" {
		return ""
	}

	jsonFiles, err := getJSONFiles()
	if err != nil {
		return ""
	}

	lowerRequested := strings.ToLower(requested)

	for _, fname := range jsonFiles {
		if strings.ToLower(fname) == lowerRequested {
			return fname
		}
	}

	return ""
}

var (
	errBadSphereName  = errors.New("invalid filename")
	errSphereNotFound = errors.New("saved SevenSphere not found")
)

// savedSphereFilename accepts only a base name of a JSON file that already
// exists in data/. Path segments are rejected so the copy endpoint cannot
// read outside that directory.
func savedSphereFilename(requested string) (string, error) {
	requested = strings.TrimSpace(requested)
	if requested == "" || requested != path.Base(requested) || strings.ContainsAny(requested, `/\`) {
		return "", errBadSphereName
	}
	if !strings.HasSuffix(strings.ToLower(requested), ".json") {
		requested += ".json"
	}
	resolved := resolveDataFilenameCaseInsensitive(requested)
	if resolved == "" {
		return "", errSphereNotFound
	}
	return resolved, nil
}

func readDataFile(filename string) ([]byte, error) {
	fileMutex.Lock()
	defer fileMutex.Unlock()
	return os.ReadFile(filename)
}

func writeFile(filename string, data []byte) (int, error) {
	fileMutex.Lock()
	defer fileMutex.Unlock()
	file, err := os.OpenFile(filename, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return 0, fmt.Errorf("File could not be opened: %v", err)
	}
	defer file.Close()
	count, err := file.Write(data)
	if err != nil {
		return 0, fmt.Errorf("File could not be written: %v", err)
	}
	return count, nil
}

// sanitizeFilename ensures the filename component is safe for the file system
func sanitizeFilename(name string) string {
	invalid := []string{"/", "\\", ":", "*", "?", "\"", "<", ">", "|"}
	for _, char := range invalid {
		name = strings.ReplaceAll(name, char, "_")
	}
	name = strings.TrimSpace(name)
	if len(name) > 50 { // Limit length to avoid excessively long filenames
		name = name[:50]
	}
	return name
}

func (p *Page) save() error {
	// Handle empty Grey value
	grey := p.Grey
	if grey == "" {
		grey = "untitled"
	}
	sanitizedGrey := sanitizeFilename(grey)

	// Collect the six color values
	colors := []string{p.Cyan, p.Blue, p.Magenta, p.Red, p.Yellow, p.Green}

	// Sort the colors to ensure order independence
	sort.Strings(colors)

	// Join with a newline separator (unlikely to appear in color values)
	combined := strings.Join(colors, "\n")

	// Compute SHA-256 hash for a unique, fixed-length identifier
	hash := sha256.Sum256([]byte(combined))
	uniqueID := hex.EncodeToString(hash[:])[:8] // Use first 8 characters for brevity

	// Construct the filename
	filename := fmt.Sprintf("%s_%s.json", sanitizedGrey, uniqueID)
	fullPath := path.Join("data", filename)

	b, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("page cannot be marshaled: %v", err)
	}

	_, err = writeFile(fullPath, b)
	if err != nil {
		return fmt.Errorf("error writing file: %v", err)
	}

	p.Filename = filename // Update the Filename field with the saved filename

	return nil
}

func readFile(filename string) ([]byte, error) {
	fileMutex.Lock()
	defer fileMutex.Unlock()
	file, err := os.Open(filename)
	if err != nil {
		return nil, fmt.Errorf("file could not be opened: %v", err)
	}
	defer file.Close()
	data := make([]byte, 2048)
	count, err := file.Read(data)
	if err != nil {
		return nil, fmt.Errorf("file could not be read: %v", err)
	}
	return data[:count], nil
}

// saveServerState saves the current Page state for a given port
func saveServerState(port int, p *Page) error {
	stateFile := path.Join("data", fmt.Sprintf("state_port_%d.json", port))
	b, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("cannot marshal server state for port %d: %v", port, err)
	}
	_, err = writeFile(stateFile, b)
	if err != nil {
		return fmt.Errorf("error writing server state for port %d: %v", port, err)
	}
	return nil
}

// loadServerState loads the saved Page state for a given port
func loadServerState(port int) (*Page, error) {
	stateFile := path.Join("data", fmt.Sprintf("state_port_%d.json", port))
	data, err := readFile(stateFile)
	if err != nil {
		// If the state file doesn't exist, return a default Page
		if os.IsNotExist(err) {
			return &Page{
				Grey:     "Grey",
				Cyan:     "Cyan",
				Blue:     "Blue",
				Magenta:  "Magenta",
				Red:      "Red",
				Yellow:   "Yellow",
				Green:    "Green",
				Filename: "Filename",
			}, nil
		}
		return nil, fmt.Errorf("error reading server state for port %d: %v", port, err)
	}
	var p Page
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("error unmarshaling server state for port %d: %v", port, err)
	}
	return &p, nil
}

// Stage 2: New view-based state persistence (preferred going forward)
func loadServerStateForView(viewID int) (*Page, error) {
	// Try new view-based file first
	stateFile := path.Join("data", fmt.Sprintf("state_view_%d.json", viewID))
	data, err := readFile(stateFile)
	if err == nil {
		var p Page
		if jsonErr := json.Unmarshal(data, &p); jsonErr == nil {
			return &p, nil
		}
	}

	// Fallback to old port-based state for migration
	return loadServerState(14285 + viewID)
}

func saveServerStateForView(viewID int, p *Page) error {
	stateFile := path.Join("data", fmt.Sprintf("state_view_%d.json", viewID))
	b, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("cannot marshal state for view %d: %v", viewID, err)
	}
	_, err = writeFile(stateFile, b)
	return err
}

func main() {
	if err := os.MkdirAll("data", 0755); err != nil {
		log.Printf("Could not create directory data: %v", err)
		return
	}

	// Stage 2: Initialize the 7 logical views (replaces per-port goroutines)
	initViews("data")

	// === Single Server Model (Stage 2 primary path) ===
	// All 7 views are now served from one process on a single port.
	// Old multi-port mode is kept for backward compatibility but is deprecated.
	mux := http.NewServeMux()

	// Button images and styles live in static/ on disk. Serving that folder
	// means a new JPEG shows up on refresh, without rebuilding the binary.
	staticServer := http.FileServer(http.Dir("static"))

	// Redirect bare root (http://localhost:14285) to the first view
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/view/?v=0", http.StatusFound)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		staticServer.ServeHTTP(w, r)
	})

	mux.HandleFunc("/favicon.ico", doNothing)

	// Core handlers (now view-aware via ?v=0..6)
	mux.HandleFunc("/view/", viewHandler)
	mux.HandleFunc("/settext/", setTextHandler)
	mux.HandleFunc("/save/", saveHandler)
	mux.HandleFunc("/json/", savedJSONHandler)
	mux.HandleFunc("/load/", loadHandler)
	mux.HandleFunc("/delete/", deleteHandler)
	mux.HandleFunc("/clear/", clearHandler)

	// Transformation handlers - now use the unified ApplyOperation
	mux.HandleFunc("/rotate/", transformHandler("rotate"))
	mux.HandleFunc("/mirror/", transformHandler("mirror"))
	mux.HandleFunc("/flip/", transformHandler("flip"))

	// All the old color pair routes now map to ApplyPairExchange
	pairRoutes := []string{"rc", "mg", "by", "cb", "bm", "mr", "ry", "yg", "gc", "cm", "br", "my", "rg", "yc", "gb"}
	for _, r := range pairRoutes {
		mux.HandleFunc("/"+r+"/", pairExchangeHandler(r))
	}

	// Sphere promotion (clicking a sphere to make it center)
	sphereRoutes := []string{"sw", "sc", "sb", "sm", "sr", "sy", "sg"}
	for _, r := range sphereRoutes {
		mux.HandleFunc("/"+r+"/", promoteHandler(r))
	}

	// Stage 2+ UX: choice when multiple matches + confirmation when creating new
	mux.HandleFunc("/load-specific/", loadSpecificHandler)
	mux.HandleFunc("/confirm-create/", confirmCreateHandler)

	// Legacy per-port routes still work for existing bookmarks/tabs during transition
	registerLegacyPortRoutes(mux)

	fmt.Println("Seven Spheres (Stage 2 - Single Server) starting on :14285")
	fmt.Println("Open http://localhost:14285/view?v=0  through  ?v=6  for the seven views")

	if err := http.ListenAndServe(":14285", mux); err != nil {
		log.Printf("server error: %v", err)
	}
}

// registerLegacyPortRoutes keeps old /?port=14285 style working during migration.
func registerLegacyPortRoutes(mux *http.ServeMux) {
	for i := 0; i < 7; i++ {
		port := 14285 + i
		// These still work but are deprecated
		mux.HandleFunc(fmt.Sprintf("/legacy/%d/view/", port), legacyViewHandler(port))
	}
}

func doNothing(w http.ResponseWriter, r *http.Request) {}

type ViewData struct {
	*Page
	JSONFiles []string
	ViewID    int
}

func (p *Page) sphereGreyHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p.Grey = ""
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) sphereCyanHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p.Grey = p.Cyan
		p.loadHandler(port)(w, r)
	}
}

func (p *Page) sphereBlueHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p.Grey = p.Blue
		p.loadHandler(port)(w, r)
	}
}

func (p *Page) sphereMagentaHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p.Grey = p.Magenta
		p.loadHandler(port)(w, r)
	}
}

func (p *Page) sphereRedHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p.Grey = p.Red
		p.loadHandler(port)(w, r)
	}
}

func (p *Page) sphereYellowHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p.Grey = p.Yellow
		p.loadHandler(port)(w, r)
	}
}

func (p *Page) sphereGreenHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p.Grey = p.Green
		p.loadHandler(port)(w, r)
	}
}

func (p *Page) loadHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		filename := r.URL.Query().Get("filename")
		if filename == "" {
			http.Error(w, "Missing filename", http.StatusBadRequest)
			return
		}
		if !strings.HasSuffix(filename, ".json") {
			filename += ".json"
		}
		fullPath := path.Join("data", filename)
		body, err := readFile(fullPath)
		if err != nil {
			// Case-insensitive fallback
			resolved := resolveDataFilenameCaseInsensitive(filename)
			if resolved != "" {
				fullPath = path.Join("data", resolved)
				body, err = readFile(fullPath)
				filename = resolved
			}
		}
		if err != nil {
			p.Grey = ""
			p.Cyan = ""
			p.Blue = ""
			p.Magenta = ""
			p.Red = ""
			p.Yellow = ""
			p.Green = ""
			p.Filename = ""
			// Save the server state
			if err := saveServerState(port, p); err != nil {
				log.Printf("Failed to save server state for port %d: %v", port, err)
			}
			jsonFiles, _ := getJSONFiles()
			data := ViewData{Page: p, JSONFiles: jsonFiles}
			renderTemplate(w, data)
			return
		}
		var newPage Page
		if err := json.Unmarshal(body, &newPage); err != nil {
			http.Error(w, "Error unmarshaling JSON", http.StatusInternalServerError)
			return
		}
		*p = newPage
		p.Filename = filename
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, _ := getJSONFiles()
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) deleteHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		filename := r.URL.Query().Get("filename")
		if filename == "" {
			http.Error(w, "Missing filename", http.StatusBadRequest)
			return
		}
		if !strings.HasSuffix(filename, ".json") {
			filename += ".json"
		}
		fullPath := path.Join("data", filename)
		err := os.Remove(fullPath)
		if err != nil {
			http.Error(w, "Error deleting file: "+err.Error(), http.StatusInternalServerError)
			return
		}
		// Refresh the page data
		p.Grey = ""
		p.Cyan = ""
		p.Blue = ""
		p.Magenta = ""
		p.Red = ""
		p.Yellow = ""
		p.Green = ""
		p.Filename = ""
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) rotateHandler(_ int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		view, unlock := getCurrentView(r)
		defer unlock()
		view.Page.Rotate()
		saveAndRender(view, w, r)
	}
}

func (p *Page) mirrorHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Magenta, &p.Yellow)
		exchange(&p.Blue, &p.Green)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) flipHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Red, &p.Cyan)
		exchange(&p.Magenta, &p.Blue)
		exchange(&p.Yellow, &p.Green)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) redCyanHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Red, &p.Cyan)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) magentaGreenHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Magenta, &p.Green)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) blueYellowHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Blue, &p.Yellow)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) cyanBlueHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Cyan, &p.Blue)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) blueMagentaHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Blue, &p.Magenta)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) magentaRedHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Magenta, &p.Red)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) redYellowHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Red, &p.Yellow)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) yellowGreenHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Yellow, &p.Green)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) greenCyanHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Green, &p.Cyan)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) cyanMagentaHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Cyan, &p.Magenta)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) blueRedHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Blue, &p.Red)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) magentaYellowHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Magenta, &p.Yellow)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) redGreenHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Red, &p.Green)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) yellowCyanHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Yellow, &p.Cyan)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) greenBlueHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exchange(&p.Green, &p.Blue)
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) clearHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p.Grey = ""
		p.Cyan = ""
		p.Blue = ""
		p.Magenta = ""
		p.Red = ""
		p.Yellow = ""
		p.Green = ""
		p.Filename = ""
		// Save the server state
		if err := saveServerState(port, p); err != nil {
			log.Printf("Failed to save server state for port %d: %v", port, err)
		}
		jsonFiles, err := getJSONFiles()
		if err != nil {
			http.Error(w, "Error reading JSON files", http.StatusInternalServerError)
			return
		}
		data := ViewData{Page: p, JSONFiles: jsonFiles}
		renderTemplate(w, data)
	}
}

func (p *Page) printPage(action string) {
	fmt.Printf("%s\n%#v\n", action, p)
}

// saveAndRender is the new centralized "after change" logic (Stage 2).
// It replaces ~150 lines of duplicated code across handlers.
func saveAndRender(view *View, w http.ResponseWriter, r *http.Request) {
	if err := saveServerStateForView(view.ID, view.Page); err != nil {
		log.Printf("Failed to save state for view %d: %v", view.ID, err)
	}
	http.Redirect(w, r, fmt.Sprintf("/view/?v=%d", view.ID), http.StatusFound)
}

// findMatchingSpheres returns all filenames in data/ whose Grey field
// matches the given name (case-insensitive). It also considers filename
// matches (case-insensitive) for robustness across different filesystems
// and previous naming conventions.
func findMatchingSpheres(name string) []string {
	if name == "" {
		return nil
	}

	jsonFiles, err := getJSONFiles()
	if err != nil {
		return nil
	}

	var results []string

	for _, fname := range jsonFiles {
		fullPath := filepath.Join("data", fname)

		body, err := readFile(fullPath)
		if err != nil {
			continue
		}

		var candidate Page
		if json.Unmarshal(body, &candidate) != nil {
			continue
		}

		// Match on Grey field (case-insensitive) — primary
		if strings.EqualFold(candidate.Grey, name) {
			results = append(results, fname)
			continue
		}

		// Secondary: match on filename (without .json), case-insensitive
		base := strings.TrimSuffix(fname, ".json")
		if strings.EqualFold(base, name) {
			results = append(results, fname)
		}
	}

	return results
}

// loadSpecificSphere loads a particular filename into the view.
// It performs a case-insensitive lookup on the filename if an exact match fails.
func loadSpecificSphere(view *View, filename string) bool {
	// First try exact match
	fullPath := filepath.Join("data", filename)
	body, err := readFile(fullPath)
	if err != nil {
		// Fallback: case-insensitive filename resolution
		resolved := resolveDataFilenameCaseInsensitive(filename)
		if resolved == "" {
			return false
		}
		fullPath = filepath.Join("data", resolved)
		body, err = readFile(fullPath)
		if err != nil {
			return false
		}
		filename = resolved // use the actual filename we found
	}

	var candidate Page
	if json.Unmarshal(body, &candidate) != nil {
		return false
	}
	*view.Page = candidate
	view.Page.Filename = filename
	return true
}

func renderTemplate(w http.ResponseWriter, data ViewData) {
	err := templates.ExecuteTemplate(w, "view.html", data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// getViewIDFromRequest extracts the logical view (0-6) from the request.
// Supports ?v=3 (new) and falls back to port-based for backward compat during Stage 2.
func getViewIDFromRequest(r *http.Request) int {
	if v := r.URL.Query().Get("v"); v != "" {
		if id, err := strconv.Atoi(v); err == nil && id >= 0 && id <= 6 {
			return id
		}
	}
	// Legacy: derive from port if running in old multi-port mode
	if port := r.URL.Query().Get("port"); port != "" {
		if p, err := strconv.Atoi(port); err == nil {
			if id := p - 14285; id >= 0 && id <= 6 {
				return id
			}
		}
	}
	return 0 // default to first view
}

// getCurrentView returns the View for this request and locks it.
func getCurrentView(r *http.Request) (*View, func()) {
	id := getViewIDFromRequest(r)
	view := getView(id)
	view.mu.Lock()
	return view, func() { view.mu.Unlock() }
}

// ======================================================
// Stage 2: Thin, view-aware handlers (replaces 30+ methods)
// ======================================================

func viewHandler(w http.ResponseWriter, r *http.Request) {
	id := getViewIDFromRequest(r)
	if r.URL.Query().Get("v") != strconv.Itoa(id) {
		http.Redirect(w, r, fmt.Sprintf("/view/?v=%d", id), http.StatusFound)
		return
	}

	view, unlock := getCurrentView(r)
	defer unlock()

	jsonFiles, _ := getJSONFiles()
	data := ViewData{Page: view.Page, JSONFiles: jsonFiles, ViewID: view.ID}
	renderTemplate(w, data)
}

func setTextHandler(w http.ResponseWriter, r *http.Request) {
	view, unlock := getCurrentView(r)
	defer unlock()

	_ = view.Page.processRawQuery(r.URL.RawQuery)
	http.Redirect(w, r, fmt.Sprintf("/view/?v=%d", view.ID), http.StatusFound)
}

func savedJSONHandler(w http.ResponseWriter, r *http.Request) {
	name, err := savedSphereFilename(r.URL.Query().Get("filename"))
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errSphereNotFound) {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	body, err := readDataFile(filepath.Join("data", name))
	if err != nil {
		http.Error(w, "saved SevenSphere could not be read", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

func saveHandler(w http.ResponseWriter, r *http.Request) {
	view, unlock := getCurrentView(r)
	defer unlock()

	_ = view.Page.processRawQuery(r.URL.RawQuery)
	_ = view.Page.save()

	saveAndRender(view, w, r)
}

func loadHandler(w http.ResponseWriter, r *http.Request) {
	view, unlock := getCurrentView(r)
	defer unlock()

	filename := r.URL.Query().Get("filename")
	if filename != "" {
		if !strings.HasSuffix(filename, ".json") {
			filename += ".json"
		}

		// Try exact first, then case-insensitive fallback
		fullPath := path.Join("data", filename)
		body, err := readFile(fullPath)
		if err != nil {
			resolved := resolveDataFilenameCaseInsensitive(filename)
			if resolved != "" {
				fullPath = path.Join("data", resolved)
				body, err = readFile(fullPath)
				filename = resolved
			}
		}

		if err == nil {
			var newP Page
			if json.Unmarshal(body, &newP) == nil {
				*view.Page = newP
				view.Page.Filename = filename
			}
		}
	}
	saveAndRender(view, w, r)
}

func deleteHandler(w http.ResponseWriter, r *http.Request) {
	view, unlock := getCurrentView(r)
	defer unlock()

	filename := r.URL.Query().Get("filename")
	if filename != "" {
		if !strings.HasSuffix(filename, ".json") {
			filename += ".json"
		}
		// Try exact, then case-insensitive
		target := path.Join("data", filename)
		if _, err := os.Stat(target); os.IsNotExist(err) {
			if resolved := resolveDataFilenameCaseInsensitive(filename); resolved != "" {
				target = path.Join("data", resolved)
			}
		}
		_ = os.Remove(target)
	}
	view.Page.Clear()
	saveAndRender(view, w, r)
}

func clearHandler(w http.ResponseWriter, r *http.Request) {
	view, unlock := getCurrentView(r)
	defer unlock()
	view.Page.Clear()
	saveAndRender(view, w, r)
}

func transformHandler(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		view, unlock := getCurrentView(r)
		defer unlock()
		view.Page.ApplyOperation(op)
		saveAndRender(view, w, r)
	}
}

func pairExchangeHandler(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		view, unlock := getCurrentView(r)
		defer unlock()
		view.Page.ApplyPairExchange(name)
		saveAndRender(view, w, r)
	}
}

func promoteHandler(route string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		viewID := getViewIDFromRequest(r)
		v := getView(viewID)

		v.mu.Lock()

		// Map route prefix to color
		color := ""
		switch route {
		case "sw":
			color = "grey"
		case "sc":
			color = "cyan"
		case "sb":
			color = "blue"
		case "sm":
			color = "magenta"
		case "sr":
			color = "red"
		case "sy":
			color = "yellow"
		case "sg":
			color = "green"
		}

		if color != "" && color != "grey" {
			v.Page.Promote(color)
		}

		promotedName := v.Page.Grey
		matches := findMatchingSpheres(promotedName)

		switch len(matches) {
		case 0:
			v.mu.Unlock()
			renderCreateConfirmation(w, viewID, promotedName, r)
			return
		case 1:
			loadSpecificSphere(v, matches[0])
			saveAndRender(v, w, r)
			v.mu.Unlock()
			return
		default:
			v.mu.Unlock()
			renderChoicePage(w, viewID, promotedName, matches, r)
			return
		}
	}
}

// renderChoicePage shows the user a list of matching SevenSpheres to choose from.
func renderChoicePage(w http.ResponseWriter, viewID int, name string, matches []string, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	var items string
	for _, fn := range matches {
		url := fmt.Sprintf("/load-specific/?filename=%s&v=%d", fn, viewID)
		items += fmt.Sprintf(`<a href="%s" class="choice-item">%s</a>`, url, fn)
	}

	cancelURL := fmt.Sprintf("/view/?v=%d", viewID)

	fmt.Fprintf(w, `<!DOCTYPE html>
<html>
<head>
<title>Choose SevenSphere</title>
<link rel="stylesheet" type="text/css" href="../stylesheets/main.css">
<style>
  .dialog {
    max-width: 520px;
    margin: 60px auto;
    background: rgba(255,255,255,0.97);
    border: 3px solid #4a3f2a;
    border-radius: 8px;
    padding: 28px 32px;
    box-shadow: 0 8px 25px rgba(0,0,0,0.3);
    font-family: system-ui, -apple-system, sans-serif;
  }
  .dialog h1 { margin-top: 0; color: #3f2a1f; font-size: 1.3rem; }
  .choice-item {
    display: block;
    background: #f4f1e9;
    border: 2px solid #8c7a5e;
    padding: 12px 18px;
    margin: 8px 0;
    border-radius: 6px;
    text-decoration: none !important;
    color: #3f2a1f !important;
    font-size: 15px !important;
  }
  .choice-item:hover { 
    background: #e8e0cc; 
    border-color: #5c4a35; 
    text-decoration: none !important;
  }
  .actions { margin-top: 24px; text-align: right; }
  .btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    padding: 11px 20px;
    border-radius: 6px;
    text-decoration: none !important;
    font-weight: 600;
    font-size: 15px !important;
    min-width: 130px;
    text-align: center;
    white-space: nowrap;
    box-sizing: border-box;
    transition: background-color 0.1s ease;
  }
  .btn-secondary { background: #666; color: white !important; }
  .btn-secondary:hover { background: #555; text-decoration: none !important; }
</style>
</head>
<body style="background:url(../images/hexagonmad.jpg) repeat center center fixed;">
  <div class="dialog">
    <h1>Multiple SevenSpheres found for "%s"</h1>
    <p>Please choose which one to load:</p>
    <div style="margin: 16px 0;">
      %s
    </div>
    <div class="actions">
      <a href="%s" class="btn btn-secondary">Cancel</a>
    </div>
  </div>
</body>
</html>`, name, items, cancelURL)
}

// renderCreateConfirmation asks the user whether to create a brand new SevenSphere.
func renderCreateConfirmation(w http.ResponseWriter, viewID int, name string, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	confirmURL := fmt.Sprintf("/confirm-create/?name=%s&v=%d&action=yes", url.QueryEscape(name), viewID)
	cancelURL := fmt.Sprintf("/view/?v=%d", viewID)

	fmt.Fprintf(w, `<!DOCTYPE html>
<html>
<head>
<title>Create New SevenSphere?</title>
<link rel="stylesheet" type="text/css" href="../stylesheets/main.css">
<style>
  .dialog {
    max-width: 480px;
    margin: 80px auto;
    background: rgba(255,255,255,0.97);
    border: 3px solid #4a3f2a;
    border-radius: 8px;
    padding: 32px 36px;
    box-shadow: 0 10px 30px rgba(0,0,0,0.35);
    text-align: center;
    font-family: system-ui, -apple-system, sans-serif;
  }
  .dialog h1 { 
    margin: 0 0 16px 0; 
    color: #3f2a1f; 
    font-size: 1.35rem; 
    line-height: 1.3;
  }
  .dialog p { 
    color: #4a3f2a; 
    font-size: 15px; 
    line-height: 1.5;
    margin: 12px 0;
  }
  .buttons {
    display: flex;
    gap: 12px;
    margin-top: 28px;
    justify-content: center;
    flex-wrap: wrap;
  }
  .btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    padding: 13px 22px;
    border-radius: 6px;
    text-decoration: none !important;
    font-weight: 600;
    font-size: 15px;
    min-width: 150px;
    text-align: center;
    white-space: nowrap;
    box-sizing: border-box;
    transition: background-color 0.1s ease, transform 0.1s ease;
  }
  .btn-primary {
    background: #4a90e2;
    color: white !important;
    border: 1px solid #3a7bc8;
  }
  .btn-primary:hover {
    background: #3a7bc8;
    transform: translateY(-1px);
  }
  .btn-secondary {
    background: #6b5c4a;
    color: white !important;
    border: 1px solid #5a4c3a;
  }
  .btn-secondary:hover {
    background: #5a4c3a;
    transform: translateY(-1px);
  }
  /* Aggressively reset any old global link styles */
  .dialog a.btn,
  .dialog a.btn:hover,
  .dialog a.btn:active,
  .dialog a.btn:focus {
    text-decoration: none !important;
    color: white !important;
    font-size: 15px !important;
  }
</style>
</head>
<body style="background:url(../images/hexagonmad.jpg) repeat center center fixed;">
  <div class="dialog">
    <h1>No existing SevenSphere found</h1>
    <p>There is no saved SevenSphere with<br>
    "<strong>%s</strong>" as the center concept.</p>
    <p>Would you like to create a new one?</p>
    
    <div class="buttons">
      <a href="%s" class="btn btn-primary">Yes, create new SevenSphere</a>
      <a href="%s" class="btn btn-secondary">No, go back</a>
    </div>
  </div>
</body>
</html>`, name, confirmURL, cancelURL)
}

// loadSpecificHandler is called when user selects one of the multiple options.
func loadSpecificHandler(w http.ResponseWriter, r *http.Request) {
	view, unlock := getCurrentView(r)
	defer unlock()

	filename := r.URL.Query().Get("filename")
	if filename != "" {
		loadSpecificSphere(view, filename)
	}
	saveAndRender(view, w, r)
}

// confirmCreateHandler handles the "Yes, create new" action.
func confirmCreateHandler(w http.ResponseWriter, r *http.Request) {
	view, unlock := getCurrentView(r)
	defer unlock()

	name := r.URL.Query().Get("name")
	action := r.URL.Query().Get("action")

	if action == "yes" && name != "" {
		// User confirmed → promote the name to center and clear the rest (new sphere)
		view.Page.Grey = name
		view.Page.Cyan = ""
		view.Page.Blue = ""
		view.Page.Magenta = ""
		view.Page.Red = ""
		view.Page.Yellow = ""
		view.Page.Green = ""
		view.Page.Filename = ""
	}

	saveAndRender(view, w, r)
}

// legacyViewHandler provides backward compat for old port-based tabs during transition.
func legacyViewHandler(port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := port - 14285
		if id < 0 || id > 6 {
			id = 0
		}
		view := getView(id)
		view.mu.Lock()
		defer view.mu.Unlock()

		jsonFiles, _ := getJSONFiles()
		data := ViewData{Page: view.Page, JSONFiles: jsonFiles, ViewID: view.ID}
		renderTemplate(w, data)
	}
}

func (p *Page) processRawQuery(query string) error {
	if query == "" {
		return nil
	}

	// Handle both full query strings and raw query strings
	query = strings.TrimPrefix(query, "?")

	// Split on & for standard query strings
	pairs := strings.Split(query, "&")
	for _, pair := range pairs {
		if pair == "" {
			continue
		}
		parts := strings.SplitN(pair, "=", 2)
		if len(parts) != 2 {
			continue
		}

		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])

		decodedValue, err := url.QueryUnescape(value)
		if err != nil {
			continue
		}

		switch key {
		case "Grey":
			p.Grey = decodedValue
		case "Cyan":
			p.Cyan = decodedValue
		case "Blue":
			p.Blue = decodedValue
		case "Magenta":
			p.Magenta = decodedValue
		case "Red":
			p.Red = decodedValue
		case "Yellow":
			p.Yellow = decodedValue
		case "Green":
			p.Green = decodedValue
		case "Filename":
			p.Filename = decodedValue
		}
	}
	return nil
}

func exchange(color1, color2 *string) {
	*color1, *color2 = *color2, *color1
}

// ======================================================
// Stage 2: Extracted, testable transformation API
// These methods replace the 25+ duplicated handler methods.
// ======================================================

func (p *Page) Rotate() {
	temp := p.Cyan
	p.Cyan = p.Green
	p.Green = p.Yellow
	p.Yellow = p.Red
	p.Red = p.Magenta
	p.Magenta = p.Blue
	p.Blue = temp
}

func (p *Page) Mirror() {
	exchange(&p.Magenta, &p.Yellow)
	exchange(&p.Blue, &p.Green)
}

func (p *Page) Flip() {
	exchange(&p.Red, &p.Cyan)
	exchange(&p.Magenta, &p.Blue)
	exchange(&p.Yellow, &p.Green)
}

func (p *Page) Clear() {
	p.Grey = ""
	p.Cyan = ""
	p.Blue = ""
	p.Magenta = ""
	p.Red = ""
	p.Yellow = ""
	p.Green = ""
	p.Filename = ""
}

// Promote moves one of the outer colors to the center (Grey).
func (p *Page) Promote(color string) {
	switch strings.ToLower(color) {
	case "cyan", "c":
		p.Grey = p.Cyan
	case "blue", "b":
		p.Grey = p.Blue
	case "magenta", "m":
		p.Grey = p.Magenta
	case "red", "r":
		p.Grey = p.Red
	case "yellow", "y":
		p.Grey = p.Yellow
	case "green", "g":
		p.Grey = p.Green
	}
}

// ApplyPairExchange performs a named complementary/adjacent exchange.
// Used to replace the dozens of specific *Handler methods.
func (p *Page) ApplyPairExchange(name string) {
	switch name {
	case "rc", "red-cyan":
		exchange(&p.Red, &p.Cyan)
	case "mg", "magenta-green":
		exchange(&p.Magenta, &p.Green)
	case "by", "blue-yellow":
		exchange(&p.Blue, &p.Yellow)
	case "cb", "cyan-blue":
		exchange(&p.Cyan, &p.Blue)
	case "bm", "blue-magenta":
		exchange(&p.Blue, &p.Magenta)
	case "mr", "magenta-red":
		exchange(&p.Magenta, &p.Red)
	case "ry", "red-yellow":
		exchange(&p.Red, &p.Yellow)
	case "yg", "yellow-green":
		exchange(&p.Yellow, &p.Green)
	case "gc", "green-cyan":
		exchange(&p.Green, &p.Cyan)
	case "cm", "cyan-magenta":
		exchange(&p.Cyan, &p.Magenta)
	case "br", "blue-red":
		exchange(&p.Blue, &p.Red)
	case "my", "magenta-yellow":
		exchange(&p.Magenta, &p.Yellow)
	case "rg", "red-green":
		exchange(&p.Red, &p.Green)
	case "yc", "yellow-cyan":
		exchange(&p.Yellow, &p.Cyan)
	case "gb", "green-blue":
		exchange(&p.Green, &p.Blue)
	}
}

// ApplyOperation is the new unified way to perform any transformation.
// This is the key to killing duplication.
func (p *Page) ApplyOperation(op string) {
	switch op {
	case "rotate":
		p.Rotate()
	case "mirror":
		p.Mirror()
	case "flip":
		p.Flip()
	case "clear":
		p.Clear()
	default:
		// Try as a pair exchange (rc, mg, by, etc.)
		p.ApplyPairExchange(op)
	}
}
