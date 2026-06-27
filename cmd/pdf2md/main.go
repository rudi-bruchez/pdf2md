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

	"pachadata.com/pdf2md/v2/internal/dotenv"
)

const version = "0.0.0-dev"

// options regroupe les valeurs des flags après parsing.
type options struct {
	out     string // fichier de sortie ; vide = stdout
	backend string // mistral | local ; vide = auto (mistral si clé, sinon local)
	lang    string // langue OCR pour le backend local (format Tesseract)
	pages   string // sous-ensemble de pages (ex. 1-10) ; vide = tout
	model   string // modèle OCR du backend cloud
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

	return convert(ctx, input, opt)
}

// convert exécute la conversion PDF -> markdown selon le backend choisi.
// À implémenter (P0) : sélection du backend, OCR, nettoyage, écriture.
func convert(ctx context.Context, input string, opt options) error {
	_ = ctx
	_ = input
	_ = opt
	return errors.New("conversion non implémentée (squelette)")
}
