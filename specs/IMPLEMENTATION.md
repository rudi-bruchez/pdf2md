# pdf2md — spécification (début)

Outil Go en ligne de commande qui convertit un PDF en markdown. Cible principale : les PDF
scannés ou à couche texte dégradée, via OCR cloud (Mistral OCR par API), avec repli local
optionnel (liteparse/Tesseract). Sortie sur `stdout` par défaut, pour composer en pipe Unix.

> Statut : amorce de spécification, à compléter au démarrage du projet. Les détails de l'API
> Mistral (endpoint, schéma de requête/réponse) sont à revérifier sur la doc à jour au moment de
> l'implémentation ; ce document fixe l'intention, pas le contrat figé.

## Raison d'être

Un outil = un travail. « Ce PDF, je le veux en markdown » est un besoin transverse qui dépasse un
projet précis : catalogue d'auteur, écriture d'ouvrages, recherche, archivage. Plutôt que de loger
un backend OCR cloud dans chaque outil consommateur, on isole la conversion dans un binaire dédié,
réutilisable, qui se branche sur les coutures existantes des autres outils.

Couture déjà prête côté Pinakes : `pinakes add <fichier> --markdown --source <pdf-original>` accepte
un markdown produit à l'extérieur. `pdf2md` s'y insère sans une ligne de code neuve dans Pinakes :

```bash
pdf2md scan.pdf > book.md
pinakes add book.md --markdown --source scan.pdf --theme conscience
```

## Principes directeurs

1. Go idiomatique : erreurs comme valeurs (`fmt.Errorf("…: %w")`), `context.Context` en premier
   paramètre, interfaces petites côté consommateur, zéro-valeur utile, stdlib avant toute
   dépendance.
2. KISS / YAGNI : la solution idiomatique la plus simple d'abord. Pas d'abstraction spéculative ni
   de palier anticipé.
3. Composable : `stdout` par défaut, codes de sortie clairs, lisible en pipe. `run()` renvoie une
   erreur ; seul `main()` appelle `os.Exit`.
4. Secrets via `.env`, jamais en dur ni dans une config versionnée (voir section dédiée).
5. Écritures de fichiers atomiques (temp + rename) quand on écrit sur disque (option `-o`).

## Surface CLI (proposée)

```
pdf2md <fichier.pdf> [options]

Options :
  -o <chemin>          écrire dans un fichier (défaut : stdout)
  --backend <nom>      mistral | local   (défaut : mistral si clé présente, sinon local)
  --lang <code>        langue OCR pour le backend local (format Tesseract, ex. fra, fra+eng)
  --pages <plage>      sous-ensemble de pages (ex. 1-10, 3, 5-)
  --model <id>         modèle OCR du backend cloud (défaut : mistral-ocr-latest)
  --env <chemin>       fichier .env à charger (défaut : ./.env)
  --raw                ne pas nettoyer le texte (pas de re-jointure/dé-césure)
  -q, --quiet          silence des messages de progression sur stderr
```

Sélection du backend par défaut : `mistral` si la clé API est disponible, sinon repli `local`
avec un avertissement sur `stderr`. `--backend` force le choix.

## Backends OCR

Interface unique, deux implémentations interchangeables. Chaque backend renvoie le même type de
résultat (markdown, éventuellement par page), que le programme nettoie ensuite de façon commune.

```go
type Result struct {
    Markdown string
    Pages    int
}

type Backend interface {
    Convert(ctx context.Context, path string, opt Options) (Result, error)
}
```

### mistral (API)

- Appel HTTP à l'API Mistral OCR (`mistral-ocr-latest`). Réponse paginée : concaténer le markdown
  des pages dans l'ordre.
- Authentification par clé API lue dans l'environnement (`MISTRAL_API_KEY`), après chargement du
  `.env`. Clé absente ⇒ le backend `mistral` n'est pas disponible (repli local + avertissement, ou
  erreur claire si `--backend mistral` explicite).
- Gestion des gros fichiers : si l'API exige un upload préalable (Files API + URL signée) plutôt
  qu'un envoi inline, encapsuler ces deux étapes dans le backend. Détail à caler sur la doc à jour.
- Aucune dépendance LLM lourde : `net/http` + `encoding/json` de la stdlib suffisent.

### local (liteparse/Tesseract)

- Repli hors-ligne, sans clé. Délègue au binaire externe `lit` (liteparse) :
  `lit parse <pdf> --format text --ocr-language <lang> -q`. Implémentation de référence à reprendre
  de `pinakes/internal/convert/ocr.go`.
- Binaire `lit` absent du PATH ⇒ backend indisponible, message explicite.

## Nettoyage du texte

Étape commune après OCR, désactivable par `--raw` : re-jointure des paragraphes, dé-césure en fin
de ligne, suppression des en-têtes/pieds répétés et des numéros de page isolés. Implémentation de
référence à reprendre de `pinakes/internal/convert/clean.go` (`cleanPDFText`).

## Secrets via `.env`

Conformément à la règle « tout nouveau projet Go » :

1. Paquet `internal/dotenv` copié (parseur `KEY=VALUE`, commentaires `#`, préfixe `export`,
   guillemets retirés). Pas de dépendance. Référence : `sylloge/internal/dotenv/`.
2. L'environnement réel l'emporte : `dotenv.Load` ne définit une clé que si elle est absente
   (`os.LookupEnv`).
3. `.env` absent = no-op silencieux, jamais fatal. Flag `--env <chemin>`, défaut `./.env`.
4. Lecture des secrets via `os.Getenv` après `dotenv.Load` au démarrage. Secret manquant ⇒ le
   backend concerné est ignoré avec avertissement, pas une erreur bloquante (sauf si ce backend est
   demandé explicitement).
5. `.env` gitignoré ; fournir un `.env.example` committé (clés vides) comme documentation.

Clé attendue : `MISTRAL_API_KEY`.

## Layout (proposé)

```
cmd/pdf2md/main.go      dispatch CLI, parsing des flags, run() -> error
internal/ocr/           interface Backend + Result + Options
internal/ocr/mistral.go backend API Mistral (net/http + encoding/json)
internal/ocr/local.go   backend liteparse (exec `lit`)
internal/clean/         nettoyage du texte OCR (repris de pinakes)
internal/dotenv/        chargeur .env (repris de sylloge)
.env.example            MISTRAL_API_KEY=
```

## Paliers (YAGNI strict)

- P0 : backend `mistral` + sortie `stdout`/`-o`, nettoyage commun, `.env`/`MISTRAL_API_KEY`,
  repli `local` via `lit`. Conversion d'un PDF en un seul markdown.
- P1 : `--pages`, extraction des images/figures référencées, sortie par page (un fichier par page).
- P2 : autres backends OCR (autre fournisseur cloud, PaddleOCR), détection scanné/propre pour
  court-circuiter l'OCR quand la couche texte est déjà bonne, cache par sha256 de la source.

## Outils externes attendus

- `lit` (liteparse) : requis seulement pour le backend `local`. Optionnel sinon.
- Accès réseau à l'API Mistral pour le backend `mistral`.

## Conventions de code

- Go idiomatique + KISS. Stdlib avant dépendance. Écritures atomiques.
- `go build ./...`, `go test ./...`, `go vet ./...`.
- Tests des backends par injection (`execCommand` substituable pour `local`, client HTTP injectable
  ou serveur de test `httptest` pour `mistral`), sur le modèle des tests de `pinakes/internal/convert`.
