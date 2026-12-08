package main

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/sreenivas-sadhu-prabhakara/whatsapp-collections-sequencer/internal/dunning"
)

// maxBodyBytes caps every request body. A CSV of a few thousand invoices is
// well inside this.
const maxBodyBytes = 4 << 20 // 4 MiB

// Server wires the local web interface and the JSON API over one Store.
// Everything is same-origin: the interface is served from the binary and talks
// to /api on the same loopback address. There is no outbound request of any
// kind.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
	today func() dunning.Date // the clock, replaceable in tests
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(), today: dunning.Today}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	if reason := refuse(r); reason != "" {
		writeError(w, http.StatusForbidden, fmt.Errorf("%s", reason))
		return
	}
	s.mux.ServeHTTP(w, r)
}

// refuse keeps other websites out of a book of customers' numbers and debts.
// A page on another site cannot read this tool's answers unless it tricks the
// browser into treating the tool as its own origin (DNS rebinding), which
// needs a domain name — so the tool answers only to localhost or a bare IP.
// And it cannot change anything, because a write from another origin is
// turned away.
func refuse(r *http.Request) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(r.Host); err == nil {
		host = h
	}
	if host != "localhost" && net.ParseIP(strings.Trim(host, "[]")) == nil {
		return "open this tool by localhost or its IP address"
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return ""
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return "changes are accepted only from the tool's own page"
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		if parsed, err := url.Parse(origin); err != nil || parsed.Host != r.Host {
			return "changes are accepted only from the tool's own page"
		}
	}
	return ""
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))

	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/log.csv", s.handleLogCSV)
	s.mux.HandleFunc("GET /api/queue.csv", s.handleQueueCSV)
	s.mux.HandleFunc("POST /api/preview", s.handlePreview)

	s.mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
	s.mux.HandleFunc("PUT /api/ladder", s.handlePutLadder)
	s.mux.HandleFunc("PUT /api/customer", s.handlePutCustomer)
	s.mux.HandleFunc("DELETE /api/customer", s.handleDeleteCustomer)
	s.mux.HandleFunc("PUT /api/invoice", s.handlePutInvoice)
	s.mux.HandleFunc("DELETE /api/invoice", s.handleDeleteInvoice)
	s.mux.HandleFunc("POST /api/event", s.handleEvent)
	s.mux.HandleFunc("POST /api/undo", s.handleUndo)
	s.mux.HandleFunc("POST /api/invoices.csv", s.handleImport)
}

// ---------- reads ----------

type invoiceView struct {
	dunning.Invoice
	Customer string        `json:"customer"`
	State    dunning.State `json:"state"`
}

type defaultsInfo struct {
	Settings dunning.Settings `json:"settings"`
	Ladder   []dunning.Step   `json:"ladder"`
}

type stateResponse struct {
	Today        dunning.Date          `json:"today"`
	AsOf         dunning.Date          `json:"asOf"`
	DataFile     string                `json:"dataFile"`
	Settings     dunning.Settings      `json:"settings"`
	Ladder       []dunning.Step        `json:"ladder"`
	Customers    []dunning.Customer    `json:"customers"`
	Invoices     []invoiceView         `json:"invoices"`
	Queue        []dunning.QueueItem   `json:"queue"`
	Summary      dunning.Summary       `json:"summary"`
	Placeholders []dunning.Placeholder `json:"placeholders"`
	Defaults     defaultsInfo          `json:"defaults"`
}

// statusOrder is how the invoice table is sorted: what needs the owner first.
var statusOrder = map[dunning.Status]int{
	dunning.StatusDue: 0, dunning.StatusExhausted: 1, dunning.StatusPromised: 2, dunning.StatusWaiting: 3,
	dunning.StatusHold: 4, dunning.StatusBlocked: 5, dunning.StatusNotDue: 6, dunning.StatusPaid: 7,
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	asOf, err := s.asOf(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	out := stateResponse{
		Today: s.today(), AsOf: asOf, DataFile: s.store.Path(),
		Placeholders: dunning.Placeholders(),
		Defaults:     defaultsInfo{Settings: dunning.DefaultSettings(), Ladder: dunning.DefaultLadder()},
		Invoices:     []invoiceView{},
	}
	s.store.Read(func(b *dunning.Book) {
		out.Settings, out.Ladder, out.Customers = b.Settings, b.Ladder, b.Customers
		out.Queue, out.Summary = b.Queue(asOf), b.Summarise(asOf)
		for _, inv := range b.Invoices {
			customer, _ := b.Customer(inv.CustomerID)
			out.Invoices = append(out.Invoices, invoiceView{Invoice: inv, Customer: customer.Name, State: b.Assess(inv, asOf)})
		}
	})
	sort.SliceStable(out.Invoices, func(i, j int) bool {
		a, c := out.Invoices[i].State, out.Invoices[j].State
		if statusOrder[a.Status] != statusOrder[c.Status] {
			return statusOrder[a.Status] < statusOrder[c.Status]
		}
		return a.DaysOverdue > c.DaysOverdue
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleLogCSV(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="collections-log.csv"`)
	// The status line goes out with the first byte, so a write that fails
	// part-way can only stop. Nothing is lost: an export does not touch the
	// data file and the owner simply downloads it again.
	s.store.Read(func(b *dunning.Book) { _ = b.WriteLogCSV(w) })
}

func (s *Server) handleQueueCSV(w http.ResponseWriter, r *http.Request) {
	asOf, err := s.asOf(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="collections-queue-`+string(asOf)+`.csv"`)
	s.store.Read(func(b *dunning.Book) { _ = b.WriteQueueCSV(w, asOf) })
}

type previewRequest struct {
	Step dunning.Step `json:"step"`
}

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	var in previewRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var out dunning.Preview
	var err error
	s.store.Read(func(b *dunning.Book) { out, err = b.Preview(in.Step, s.today()) })
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ---------- writes ----------

// change runs one edit against the book and answers with the fresh state, so
// the page always redraws from what was actually saved.
func (s *Server) change(w http.ResponseWriter, r *http.Request, fn func(b *dunning.Book) error) {
	if err := s.store.Write(fn); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

type settingsRequest struct {
	dunning.Settings
	UPILimit string `json:"upiLimit"` // rupees as typed; parsed here, never as a float
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(in.UPILimit) != "" {
		limit, err := dunning.ParseRupees(in.UPILimit)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("UPI limit: %w", err))
			return
		}
		in.Settings.UPILimit = limit
	}
	s.change(w, r, func(b *dunning.Book) error { return b.SetSettings(in.Settings) })
}

type ladderRequest struct {
	Steps []dunning.Step `json:"steps"`
}

func (s *Server) handlePutLadder(w http.ResponseWriter, r *http.Request) {
	var in ladderRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.change(w, r, func(b *dunning.Book) error { return b.SetLadder(in.Steps) })
}

func (s *Server) handlePutCustomer(w http.ResponseWriter, r *http.Request) {
	var in dunning.Customer
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.change(w, r, func(b *dunning.Book) error {
		_, err := b.PutCustomer(in)
		return err
	})
}

func (s *Server) handleDeleteCustomer(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, func(b *dunning.Book) error { return b.RemoveCustomer(r.URL.Query().Get("id")) })
}

type invoiceRequest struct {
	ID         string       `json:"id"`
	CustomerID string       `json:"customerId"`
	Number     string       `json:"number"`
	IssuedOn   dunning.Date `json:"issuedOn"`
	DueOn      dunning.Date `json:"dueOn"`
	Amount     string       `json:"amount"`
}

func (s *Server) handlePutInvoice(w http.ResponseWriter, r *http.Request) {
	var in invoiceRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	amount, err := dunning.ParseRupees(in.Amount)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.change(w, r, func(b *dunning.Book) error {
		_, err := b.PutInvoice(dunning.Invoice{ID: in.ID, CustomerID: in.CustomerID, Number: in.Number,
			IssuedOn: in.IssuedOn, DueOn: in.DueOn, Amount: amount})
		return err
	})
}

func (s *Server) handleDeleteInvoice(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, func(b *dunning.Book) error { return b.RemoveInvoice(r.URL.Query().Get("id")) })
}

type eventRequest struct {
	InvoiceID string            `json:"invoiceId"`
	Kind      dunning.EventKind `json:"kind"`
	On        dunning.Date      `json:"on"`
	StepKey   string            `json:"stepKey"`
	Text      string            `json:"text"`
	Amount    string            `json:"amount"`
	PromiseOn dunning.Date      `json:"promiseOn"`
	Note      string            `json:"note"`
}

func (s *Server) handleEvent(w http.ResponseWriter, r *http.Request) {
	var in eventRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	ev := dunning.Event{Kind: in.Kind, On: in.On, StepKey: in.StepKey, Text: in.Text, PromiseOn: in.PromiseOn, Note: in.Note}
	if strings.TrimSpace(in.Amount) != "" {
		amount, err := dunning.ParseRupees(in.Amount)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		ev.Amount = amount
	}
	s.change(w, r, func(b *dunning.Book) error { return b.Record(in.InvoiceID, ev, s.today()) })
}

func (s *Server) handleUndo(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, func(b *dunning.Book) error {
		_, err := b.Undo(r.URL.Query().Get("id"))
		return err
	})
}

type importResponse struct {
	Added    int      `json:"added"`
	Warnings []string `json:"warnings"`
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Errorf("that file is too large to import: %w", err))
		return
	}
	var out importResponse
	if err := s.store.Write(func(b *dunning.Book) error {
		var err error
		out.Added, out.Warnings, err = b.ImportInvoices(strings.NewReader(string(body)))
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ---------- plumbing ----------

// asOf reads the day being asked about. The interface normally leaves it off
// and gets today, but it can be set to look ahead — "what goes out on Monday?"
func (s *Server) asOf(r *http.Request) (dunning.Date, error) {
	parsed, err := dunning.ParseDate(r.URL.Query().Get("asOf"))
	if err != nil {
		return "", err
	}
	if parsed == "" {
		return s.today(), nil
	}
	return parsed, nil
}

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
