// Commande pdf2md : convertit un PDF en markdown (OCR cloud Mistral, repli local
// liteparse). Sortie sur stdout par défaut, pour composer en pipe Unix.
//
// Squelette : le parsing des flags, le chargement du .env et la validation des
// arguments sont en place ; la conversion elle-même reste à implémenter (P0).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"time"

	"pachadata.com/pdf2md/v2/internal/atomic"
	"pachadata.com/pdf2md/v2/internal/batch"
	"pachadata.com/pdf2md/v2/internal/clean"
	"pachadata.com/pdf2md/v2/internal/discovery"
	"pachadata.com/pdf2md/v2/internal/dotenv"
	"pachadata.com/pdf2md/v2/internal/ocr"
	"pachadata.com/pdf2md/v2/internal/sidecar"
)

const version = "0.0.0-dev"

// options regroupe les valeurs des flags après parsing.
type options struct {
	out          string // fichier de sortie ; vide = <base>.md à côté du PDF
	backend      string // mistral | local ; vide = auto (mistral si clé, sinon local)
	lang         string // langue OCR pour le backend local (format Tesseract)
	pages        string // sous-ensemble de pages (ex. 1-10) ; vide = tout
	model        string // modèle OCR du backend cloud
	baseURL      string // endpoint OCR (vide = API publique)
	env          string // chemin du .env à charger
	tableFormat  string // format des tableaux OCR (vide = markdown)
	logFormat    string // text | json (défaut text)
	raw          bool   // ne pas nettoyer le texte OCR
	quiet        bool   // silence des messages de progression sur stderr
	showVersion  bool   // afficher la version et quitter
	writeSidecar bool   // écrire un sidecar .ocr.json à côté de chaque PDF réussi
}

func main() {
	// Annule proprement sur SIGINT/SIGTERM.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	code, err := dispatch(ctx, os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "pdf2md:", err)
	}
	os.Exit(code)
}

// dispatch route vers le mode fichier unique, scan ou resume, et renvoie le
// code de sortie (0 succès, 1 erreur fatale, 2 succès partiel).
func dispatch(ctx context.Context, args []string) (int, error) {
	if len(args) > 0 && (args[0] == "scan" || args[0] == "resume") {
		sub := args[0]
		opt, sopt, root, err := parseScanFlags(sub, args[1:])
		if err != nil {
			return 1, err
		}
		if err := setupLogger(opt.logFormat); err != nil {
			return 1, err
		}
		if err := loadEnvAndStat(opt, root, true); err != nil {
			return 1, err
		}
		// Le backend n'est pas nécessaire pour un scan en dry-run.
		var bb ocr.BatchBackend
		if !(sub == "scan" && sopt.dryRun) {
			backend, err := buildBackend(opt)
			if err != nil {
				return 1, err
			}
			var ok bool
			bb, ok = backend.(ocr.BatchBackend)
			if !ok {
				return 1, errors.New("le mode scan nécessite le backend mistral (traitement par lot) ; définir MISTRAL_API_KEY ou --backend mistral")
			}
		}
		var sum summary
		if sub == "scan" {
			sum, err = runScan(ctx, bb, root, opt, sopt, pollUntilDone)
		} else {
			sum, err = runResume(ctx, bb, root, opt, pollUntilDone)
		}
		if err != nil {
			return 1, err
		}
		if !opt.quiet {
			logSummary(sub, root, sum)
		}
		if sum.failed > 0 {
			return 2, nil
		}
		return 0, nil
	}

	// Mode fichier unique.
	opt, input, err := parseFileFlags(args)
	if err != nil {
		return 1, err
	}
	if opt.showVersion {
		fmt.Println("pdf2md", version)
		return 0, nil
	}
	if err := setupLogger(opt.logFormat); err != nil {
		return 1, err
	}
	if err := loadEnvAndStat(opt, input, false); err != nil {
		return 1, err
	}
	backend, err := buildBackend(opt)
	if err != nil {
		return 1, err
	}
	if err := runFile(ctx, backend, input, opt); err != nil {
		return 1, err
	}
	return 0, nil
}

func parseFileFlags(args []string) (options, string, error) {
	fs := flag.NewFlagSet("pdf2md", flag.ContinueOnError)
	var opt options
	fs.StringVar(&opt.out, "o", "", "chemin de sortie (- pour stdout) ; défaut : <fichier>.md à côté")
	fs.StringVar(&opt.backend, "backend", "", "mistral | local (défaut : auto)")
	fs.StringVar(&opt.lang, "lang", "fra", "langue OCR du backend local (P1)")
	fs.StringVar(&opt.pages, "pages", "", "sous-ensemble de pages (ex. 1-10, 3, 5-) ; mode fichier unique")
	fs.StringVar(&opt.model, "model", "mistral-ocr-latest", "modèle OCR cloud")
	fs.StringVar(&opt.baseURL, "base-url", "", "endpoint OCR (défaut : API publique)")
	fs.StringVar(&opt.env, "env", ".env", "fichier .env à charger")
	fs.StringVar(&opt.logFormat, "log-format", "text", "format des logs : text | json")
	fs.BoolVar(&opt.raw, "raw", false, "ne pas nettoyer le texte OCR")
	fs.BoolVar(&opt.quiet, "quiet", false, "silence des messages de progression")
	fs.BoolVar(&opt.quiet, "q", false, "alias de --quiet")
	fs.BoolVar(&opt.showVersion, "version", false, "afficher la version et quitter")
	fs.BoolVar(&opt.writeSidecar, "write-sidecar-json", false, "écrire un sidecar .ocr.json à côté de chaque PDF réussi")
	if err := fs.Parse(args); err != nil {
		return opt, "", err
	}
	if opt.showVersion {
		return opt, "", nil
	}
	rest := fs.Args()
	if len(rest) != 1 {
		fs.Usage()
		return opt, "", errors.New("attendu exactement un fichier PDF en argument")
	}
	return opt, rest[0], nil
}

func parseScanFlags(sub string, args []string) (options, scanOptions, string, error) {
	fs := flag.NewFlagSet("pdf2md "+sub, flag.ContinueOnError)
	var opt options
	var sopt scanOptions
	var excludes multiFlag
	fs.StringVar(&opt.backend, "backend", "", "mistral | local (défaut : auto)")
	fs.StringVar(&opt.model, "model", "mistral-ocr-latest", "modèle OCR cloud")
	fs.StringVar(&opt.baseURL, "base-url", "", "endpoint OCR (défaut : API publique)")
	fs.StringVar(&opt.env, "env", ".env", "fichier .env à charger")
	fs.StringVar(&opt.logFormat, "log-format", "text", "format des logs : text | json")
	fs.BoolVar(&opt.raw, "raw", false, "ne pas nettoyer le texte OCR")
	fs.BoolVar(&opt.quiet, "quiet", false, "silence des messages de progression")
	fs.BoolVar(&opt.quiet, "q", false, "alias de --quiet")
	fs.BoolVar(&opt.writeSidecar, "write-sidecar-json", false, "écrire un sidecar .ocr.json à côté de chaque PDF réussi")
	if sub == "scan" {
		fs.Var(&excludes, "exclude-glob", "motif d'exclusion, répétable")
		fs.BoolVar(&sopt.includeHidden, "include-hidden", false, "inclure les fichiers cachés")
		fs.BoolVar(&sopt.followSymlinks, "follow-symlinks", false, "suivre les liens symboliques")
		fs.BoolVar(&sopt.force, "force", false, "retraiter même si à jour")
		fs.BoolVar(&sopt.dryRun, "dry-run", false, "planifier sans soumettre")
		fs.IntVar(&sopt.maxItems, "max-batch-items", 0, "taille max d'un lot (0 = illimité)")
		fs.DurationVar(&sopt.pollInterval, "poll-interval", 10*time.Second, "fréquence de poll des jobs")
		fs.StringVar(&opt.tableFormat, "table-format", "markdown", "format des tableaux (markdown par défaut)")
		fs.IntVar(&sopt.maxBytes, "max-batch-bytes", 100_000_000, "taille max approximative du JSONL d'un lot, en octets (0 = illimité)")
	}
	if err := fs.Parse(args); err != nil {
		return opt, sopt, "", err
	}
	sopt.excludeGlobs = excludes
	rest := fs.Args()
	if len(rest) != 1 {
		fs.Usage()
		return opt, sopt, "", fmt.Errorf("usage : pdf2md %s <répertoire>", sub)
	}
	return opt, sopt, rest[0], nil
}

// multiFlag accumule les occurrences répétées d'un flag string.
type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

// loadEnvAndStat charge le .env et vérifie que la cible existe. dir indique si
// la cible doit être un répertoire.
func loadEnvAndStat(opt options, target string, dir bool) error {
	info, err := os.Stat(target)
	if err != nil {
		return fmt.Errorf("cible : %w", err)
	}
	if dir && !info.IsDir() {
		return fmt.Errorf("%s n'est pas un répertoire", target)
	}
	if !dir && info.IsDir() {
		return fmt.Errorf("%s est un répertoire (utiliser scan)", target)
	}
	if err := dotenv.Load(opt.env); err != nil {
		return fmt.Errorf("chargement de %s : %w", opt.env, err)
	}
	return nil
}

// logSummary écrit le résumé final sur stderr sauf si --quiet.
func logSummary(mode, root string, sum summary) {
	slog.Info("run_summary",
		"mode", mode, "root", root,
		"discovered", sum.discovered, "skipped", sum.skipped,
		"submitted", sum.submitted, "succeeded", sum.succeeded, "failed", sum.failed)
}

// newLogHandler choisit le handler slog selon le format demandé.
func newLogHandler(format string, w io.Writer) (slog.Handler, error) {
	switch format {
	case "", "text":
		return slog.NewTextHandler(w, nil), nil
	case "json":
		return slog.NewJSONHandler(w, nil), nil
	default:
		return nil, fmt.Errorf("format de log inconnu %q (text|json)", format)
	}
}

// setupLogger installe le logger par défaut sur stderr selon --log-format.
func setupLogger(format string) error {
	h, err := newLogHandler(format, os.Stderr)
	if err != nil {
		return err
	}
	slog.SetDefault(slog.New(h))
	return nil
}

// selectBackend choisit le backend selon le flag explicite et la présence d'une
// clé Mistral. warn signale un repli (à journaliser sur stderr).
func selectBackend(explicit string, hasKey bool) (name string, warn bool) {
	if explicit != "" {
		return explicit, false
	}
	if hasKey {
		return "mistral", false
	}
	return "local", true
}

// buildBackend construit le backend OCR : explicite via --backend, sinon auto
// (mistral si clé, sinon repli local avec avertissement).
func buildBackend(opt options) (ocr.Backend, error) {
	hasKey := os.Getenv("MISTRAL_API_KEY") != ""
	name, warn := selectBackend(opt.backend, hasKey)
	if warn {
		slog.Warn("MISTRAL_API_KEY absente, repli sur l'OCR local lit")
	}
	baseURL := opt.baseURL
	if baseURL == "" {
		baseURL = os.Getenv("MISTRAL_BASE_URL")
	}
	b, err := ocr.New(name, ocr.Config{
		APIKey:    os.Getenv("MISTRAL_API_KEY"),
		BaseURL:   baseURL,
		UserAgent: "pdf2md/" + version,
	})
	if err != nil && warn {
		return nil, fmt.Errorf("aucun backend disponible (ni clé Mistral ni binaire lit) : %w", err)
	}
	return b, err
}

// writeSidecarFile écrit le sidecar .ocr.json à côté du PDF source.
func writeSidecarFile(pdfPath string, res ocr.Result, model string) error {
	data, err := sidecar.JSON(res, model, pdfPath)
	if err != nil {
		return err
	}
	return atomic.WriteFile(discovery.SidecarPath(pdfPath), data, 0o644)
}

// writeErrorFile écrit un diagnostic d'échec à côté du PDF (best-effort).
func writeErrorFile(pdfPath, msg string) {
	content := fmt.Sprintf("source: %s\nerreur: %s\n", pdfPath, msg)
	if err := atomic.WriteFile(discovery.ErrorPath(pdfPath), []byte(content), 0o644); err != nil {
		slog.Warn("écriture .ocr.err.txt impossible", "path", discovery.ErrorPath(pdfPath), "err", err)
	}
}

// removeStaleError supprime un .ocr.err.txt périmé après un succès (best-effort).
func removeStaleError(pdfPath string) {
	if err := os.Remove(discovery.ErrorPath(pdfPath)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("suppression .ocr.err.txt impossible", "path", discovery.ErrorPath(pdfPath), "err", err)
	}
}

// ocrOptions traduit les flags CLI en options OCR.
func ocrOptions(opt options) ocr.Options {
	tf := opt.tableFormat
	if tf == "" {
		tf = "markdown"
	}
	return ocr.Options{
		Model:       opt.model,
		TableFormat: tf,
		Pages:       opt.pages,
		Lang:        opt.lang,
		Raw:         opt.raw,
	}
}

// runFile convertit un seul PDF et écrit le markdown (par défaut <base>.md à
// côté ; -o pour un chemin explicite, -o - pour stdout).
func runFile(ctx context.Context, b ocr.Backend, input string, opt options) error {
	res, err := b.Convert(ctx, input, ocrOptions(opt))
	if err != nil {
		return fmt.Errorf("conversion de %s : %w", input, err)
	}
	md := clean.Render([]string{res.Markdown}, opt.raw)

	switch opt.out {
	case "-":
		if _, err := os.Stdout.WriteString(md); err != nil {
			return err
		}
	case "":
		if err := atomic.WriteFile(discovery.MarkdownPath(input), []byte(md), 0o644); err != nil {
			return err
		}
	default:
		if err := atomic.WriteFile(opt.out, []byte(md), 0o644); err != nil {
			return err
		}
	}
	if opt.writeSidecar {
		if err := writeSidecarFile(input, res, opt.model); err != nil {
			return fmt.Errorf("sidecar de %s : %w", input, err)
		}
	}
	removeStaleError(input)
	return nil
}

type scanOptions struct {
	excludeGlobs   []string
	includeHidden  bool
	followSymlinks bool
	force          bool
	dryRun         bool
	maxItems       int
	maxBytes       int // borne de taille approximative du JSONL d'un lot (octets) ; 0 = illimité
	pollInterval   time.Duration
}

type summary struct {
	discovered, skipped, submitted, succeeded, failed int
}

type pollFunc func(ctx context.Context, b ocr.BatchBackend, h ocr.BatchHandle, interval time.Duration) (ocr.BatchStatus, error)

// pollUntilDone interroge le job jusqu'à un état terminal, avec un intervalle.
func pollUntilDone(ctx context.Context, b ocr.BatchBackend, h ocr.BatchHandle, interval time.Duration) (ocr.BatchStatus, error) {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	for {
		st, err := b.PollBatch(ctx, h)
		if err != nil {
			return ocr.BatchStatus{}, err
		}
		if st.State != ocr.BatchRunning {
			return st, nil
		}
		select {
		case <-ctx.Done():
			return ocr.BatchStatus{}, ctx.Err()
		case <-time.After(interval):
		}
	}
}

// runResume relit le journal des jobs en vol, les termine, écrit les .md
// manquants, puis supprime le journal.
func runResume(ctx context.Context, b ocr.BatchBackend, root string, opt options, poll pollFunc) (summary, error) {
	var sum summary
	jr, ok, err := batch.Load(root)
	if err != nil {
		return sum, err
	}
	if !ok {
		return sum, nil // rien à reprendre
	}
	for _, h := range jr.Jobs {
		st, err := poll(ctx, b, h, 0)
		if err != nil {
			return sum, err
		}
		if st.State != ocr.BatchSuccess {
			_ = batch.Remove(root) // ne pas laisser un journal orphelin bloquer les runs futurs
			return sum, fmt.Errorf("reprise : job %s en échec (%s)", h.JobID, st.State)
		}
		if st.OutputFileID != "" {
			h.OutputFileID = st.OutputFileID
		}
		s, f, err := writeResults(ctx, b, h, opt)
		if err != nil {
			return sum, err
		}
		sum.succeeded += s
		sum.failed += f
	}
	if err := batch.Remove(root); err != nil {
		return sum, err
	}
	return sum, nil
}

// runScan découvre, classe, soumet par lots, poll, récupère, écrit les .md.
// En mode dry-run, la fonction retourne après le comptage sans jamais utiliser
// le backend b (qui peut être nil dans ce cas). La reprise implicite a lieu
// avant la classification pour que les .md récupérés ne soient pas resoumis.
func runScan(ctx context.Context, b ocr.BatchBackend, root string, opt options, sopt scanOptions, poll pollFunc) (summary, error) {
	var sum summary

	pdfs, err := discovery.Walk(root, discovery.Options{
		ExcludeGlobs:   sopt.excludeGlobs,
		IncludeHidden:  sopt.includeHidden,
		FollowSymlinks: sopt.followSymlinks,
	})
	if err != nil {
		return sum, err
	}
	sum.discovered = len(pdfs)

	// Le dry-run s'arrête ici : on ne touche jamais au backend.
	if sopt.dryRun {
		for _, p := range pdfs {
			if sopt.force {
				continue
			}
			need, err := discovery.NeedsProcessing(p)
			if err != nil {
				return sum, err
			}
			if !need {
				sum.skipped++
			}
		}
		return sum, nil
	}

	// Reprise implicite avant la classification : les .md récupérés par la
	// reprise seront vus comme "à jour" et skippés à l'étape suivante.
	if !sopt.force {
		if _, ok, _ := batch.Load(root); ok {
			rs, err := runResume(ctx, b, root, opt, poll)
			if err != nil {
				return sum, err
			}
			sum.succeeded += rs.succeeded
			sum.failed += rs.failed
		}
	}

	// Classification après la reprise : les fichiers déjà écrits sont skippés.
	var todo []string
	for _, p := range pdfs {
		if sopt.force {
			todo = append(todo, p)
			continue
		}
		need, err := discovery.NeedsProcessing(p)
		if err != nil {
			return sum, err
		}
		if need {
			todo = append(todo, p)
		} else {
			sum.skipped++
		}
	}

	if len(todo) == 0 {
		return sum, nil
	}

	jobs := batch.PlanJobs(root, todo)
	for _, chunk := range batch.ChunkBySize(jobs, sopt.maxItems, sopt.maxBytes) {
		h, err := b.SubmitBatch(ctx, chunk, ocrOptions(opt))
		if err != nil {
			return sum, err
		}
		sum.submitted += len(chunk)

		jr := batch.Journal{ToolVersion: version, Model: opt.model, BaseURL: opt.baseURL, Jobs: []ocr.BatchHandle{h}}
		if err := batch.Save(root, jr); err != nil {
			return sum, err
		}

		st, err := poll(ctx, b, h, sopt.pollInterval)
		if err != nil {
			return sum, err
		}
		if st.State != ocr.BatchSuccess {
			return sum, fmt.Errorf("job batch %s en échec (%s)", h.JobID, st.State)
		}
		h.OutputFileID = st.OutputFileID

		s, f, err := writeResults(ctx, b, h, opt)
		if err != nil {
			return sum, err
		}
		sum.succeeded += s
		sum.failed += f

		if err := batch.Remove(root); err != nil {
			return sum, err
		}
	}
	return sum, nil
}

// writeResults récupère les résultats d'un lot et écrit les .md voisins.
func writeResults(ctx context.Context, b ocr.BatchBackend, h ocr.BatchHandle, opt options) (succeeded, failed int, err error) {
	results, err := b.FetchResults(ctx, h)
	if err != nil {
		return 0, 0, err
	}
	for _, r := range results {
		path, ok := h.Mapping[r.CustomID]
		if !ok {
			failed++
			continue
		}
		if r.Err != "" {
			writeErrorFile(path, r.Err)
			failed++
			continue
		}
		md := clean.Render([]string{r.Result.Markdown}, opt.raw)
		if err := atomic.WriteFile(discovery.MarkdownPath(path), []byte(md), 0o644); err != nil {
			return succeeded, failed, err
		}
		if opt.writeSidecar {
			if err := writeSidecarFile(path, r.Result, opt.model); err != nil {
				return succeeded, failed, err
			}
		}
		removeStaleError(path)
		succeeded++
	}
	return succeeded, failed, nil
}
