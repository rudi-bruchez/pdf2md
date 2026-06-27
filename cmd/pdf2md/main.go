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
	"os"
	"os/signal"
	"time"

	"pachadata.com/pdf2md/v2/internal/atomic"
	"pachadata.com/pdf2md/v2/internal/batch"
	"pachadata.com/pdf2md/v2/internal/clean"
	"pachadata.com/pdf2md/v2/internal/discovery"
	"pachadata.com/pdf2md/v2/internal/dotenv"
	"pachadata.com/pdf2md/v2/internal/ocr"
)

const version = "0.0.0-dev"

// options regroupe les valeurs des flags après parsing.
type options struct {
	out     string // fichier de sortie ; vide = <base>.md à côté du PDF
	backend string // mistral | local ; vide = auto (mistral si clé, sinon local)
	lang    string // langue OCR pour le backend local (format Tesseract)
	pages   string // sous-ensemble de pages (ex. 1-10) ; vide = tout
	model   string // modèle OCR du backend cloud
	baseURL string // endpoint OCR (vide = API publique)
	env     string // chemin du .env à charger
	raw     bool   // ne pas nettoyer le texte OCR
	quiet   bool   // silence des messages de progression sur stderr
}

func main() {
	// Annule proprement sur SIGINT/SIGTERM.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "pdf2md:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("pdf2md", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage : pdf2md <fichier.pdf> [options]\n\n")
		fmt.Fprintf(fs.Output(), "Convertit un PDF en markdown (OCR). Sortie sur stdout par défaut.\n\n")
		fs.PrintDefaults()
	}

	var (
		opt         options
		showVersion bool
	)
	fs.StringVar(&opt.out, "o", "", "écrire dans un fichier (défaut : stdout)")
	fs.StringVar(&opt.backend, "backend", "", "mistral | local (défaut : auto)")
	fs.StringVar(&opt.lang, "lang", "fra", "langue OCR du backend local (format Tesseract, ex. fra, fra+eng)")
	fs.StringVar(&opt.pages, "pages", "", "sous-ensemble de pages (ex. 1-10, 3, 5-)")
	fs.StringVar(&opt.model, "model", "mistral-ocr-latest", "modèle OCR du backend cloud")
	fs.StringVar(&opt.baseURL, "base-url", "", "endpoint OCR (défaut : API publique) ; MISTRAL_BASE_URL équivalent")
	fs.StringVar(&opt.env, "env", ".env", "fichier .env à charger")
	fs.BoolVar(&opt.raw, "raw", false, "ne pas nettoyer le texte OCR (pas de re-jointure/dé-césure)")
	fs.BoolVar(&opt.quiet, "quiet", false, "silence des messages de progression sur stderr")
	fs.BoolVar(&opt.quiet, "q", false, "alias de --quiet")
	fs.BoolVar(&showVersion, "version", false, "afficher la version et quitter")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if showVersion {
		fmt.Println("pdf2md", version)
		return nil
	}

	rest := fs.Args()
	if len(rest) != 1 {
		fs.Usage()
		return errors.New("attendu exactement un fichier PDF en argument")
	}
	input := rest[0]
	if _, err := os.Stat(input); err != nil {
		return fmt.Errorf("fichier d'entrée : %w", err)
	}

	// Secrets via .env : ne définit que les clés absentes de l'environnement
	// réel ; fichier absent = no-op silencieux.
	if err := dotenv.Load(opt.env); err != nil {
		return fmt.Errorf("chargement de %s : %w", opt.env, err)
	}

	// Construit le backend OCR (P0 : mistral).
	backend, err := buildBackend(opt)
	if err != nil {
		return err
	}
	return runFile(ctx, backend, input, opt)
}

// buildBackend construit le backend OCR demandé à partir des options et de
// l'environnement (clé et base-url).
func buildBackend(opt options) (ocr.Backend, error) {
	name := opt.backend
	if name == "" {
		name = "mistral"
	}
	baseURL := opt.baseURL
	if baseURL == "" {
		baseURL = os.Getenv("MISTRAL_BASE_URL")
	}
	return ocr.New(name, ocr.Config{
		APIKey:    os.Getenv("MISTRAL_API_KEY"),
		BaseURL:   baseURL,
		UserAgent: "pdf2md/" + version,
	})
}

// ocrOptions traduit les flags CLI en options OCR.
func ocrOptions(opt options) ocr.Options {
	return ocr.Options{
		Model:       opt.model,
		TableFormat: "markdown",
		Pages:       opt.pages,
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
		_, err := os.Stdout.WriteString(md)
		return err
	case "":
		return atomic.WriteFile(discovery.MarkdownPath(input), []byte(md), 0o644)
	default:
		return atomic.WriteFile(opt.out, []byte(md), 0o644)
	}
}

type scanOptions struct {
	excludeGlobs   []string
	includeHidden  bool
	followSymlinks bool
	force          bool
	dryRun         bool
	maxItems       int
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

// runScan découvre, classe, soumet par lots, poll, récupère, écrit les .md.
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

	if sopt.dryRun || len(todo) == 0 {
		return sum, nil
	}

	jobs := batch.PlanJobs(root, todo)
	for _, chunk := range batch.Chunk(jobs, sopt.maxItems) {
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
			failed++
			continue
		}
		md := clean.Render([]string{r.Result.Markdown}, opt.raw)
		if err := atomic.WriteFile(discovery.MarkdownPath(path), []byte(md), 0o644); err != nil {
			return succeeded, failed, err
		}
		succeeded++
	}
	return succeeded, failed, nil
}
