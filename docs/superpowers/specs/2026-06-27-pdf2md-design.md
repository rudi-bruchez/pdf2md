# pdf2md : spécification de design

Date : 2026-06-27
Statut : design validé en brainstorm, prêt pour le plan d'implémentation.

Outil Go en ligne de commande qui convertit des PDF en Markdown via OCR. Deux modes au-dessus
d'un moteur 1-PDF partagé : un mode fichier unique et un mode corpus récursif en batch Mistral.
Cette spec réconcilie les deux amorces présentes dans `specs/` (`IMPLEMENTATION.md`, vision pipe
minimale, et `spec-utilitaire-go-ocr-markdown.md`, vision récursive/batch) en gardant l'esprit
KISS, stdlib d'abord, de la première.

## 1. Raison d'être

Un outil, un travail : « ce PDF, je le veux en Markdown ». Besoin transverse (catalogue d'auteur,
écriture d'ouvrages, recherche, archivage). On isole la conversion dans un binaire dédié,
réutilisable, plutôt que de loger un backend OCR dans chaque outil consommateur.

Couture déjà prête côté Pinakes : `pinakes add <fichier> --markdown --source <pdf-original>`
accepte un Markdown produit à l'extérieur. `pdf2md` s'y insère :

```bash
pdf2md livre.pdf            # écrit livre.md à côté
pinakes add livre.md --markdown --source livre.pdf --theme conscience
```

## 2. Principes directeurs

1. Go idiomatique : erreurs comme valeurs (`fmt.Errorf("…: %w")`), `context.Context` en premier
   paramètre, interfaces petites côté consommateur, zéro-valeur utile, stdlib avant dépendance.
2. KISS / YAGNI : la solution idiomatique la plus simple d'abord, pas d'abstraction spéculative.
3. Modularité OCR : l'abstraction backend est le pivot du design, posée dès le P0 même avec une
   seule implémentation, pour brancher d'autres clients OCR plus tard sans refonte.
4. Secrets via `.env`, jamais en dur ni dans une config versionnée (section 11).
5. Écritures de fichiers atomiques (temp + rename).
6. `run()` renvoie une erreur, seul `main()` appelle `os.Exit`.

## 3. Décisions structurantes (issues du brainstorm)

| Sujet | Décision | Raison |
|-------|----------|--------|
| Forme | Outil complet récursif + batch, bâti par couches sur un moteur 1-PDF | Réconcilie les deux specs |
| État « déjà traité » | mtime façon make, aucune empreinte stockée | Le plus simple, prévisible, zéro fichier caché |
| Stockage d'état | Aucune base d'état (ni SQLite ni manifest) | stdlib d'abord, échelle réelle modeste (10-20 PDF) |
| Reprise batch | Journal transitoire des jobs en vol, supprimé après consommation | Seul état non reconstructible, sans base persistante |
| Backend local liteparse | Repoussé en P1 | Garder le P0 resserré sur un seul backend cloud |
| Base-URL Mistral | Configurable dès le P0 | Ouvre la porte au self-host OCR 4 sans refonte |
| Sortie fichier unique | `.md` à côté du PDF par défaut | Cohérent avec le mode scan |
| Stockage d'état lourd (cobra, SQLite) | Écarté | stdlib d'abord |

## 4. Surface CLI

Trois invocations, dispatch sur le premier argument (`scan`/`resume` = sous-commande, sinon chemin
de fichier PDF).

### 4.1 Mode fichier unique

```
pdf2md <fichier.pdf> [options]
```

Un seul appel OCR synchrone (`/v1/ocr` process), pas de JSONL, pas de polling, pas de journal.
Écrit `<fichier>.md` à côté du PDF par défaut.

Options :

```
  -o <chemin>        chemin de sortie explicite (- pour stdout) ; défaut : <fichier>.md à côté
  --backend <nom>    mistral (défaut) ; local en P1
  --model <id>       modèle OCR cloud (défaut : mistral-ocr-latest)
  --base-url <url>   endpoint OCR (défaut : API publique) ; MISTRAL_BASE_URL équivalent
  --pages <plage>    sous-ensemble de pages (P1)
  --raw              ne pas nettoyer (pas de re-jointure / dé-césure)
  --env <chemin>     fichier .env à charger (défaut : ./.env)
  -q, --quiet        silence des messages de progression sur stderr
  --version          afficher la version et quitter
```

### 4.2 Mode corpus

```
pdf2md scan <répertoire> [options]
```

Scan récursif, batch Mistral, écrit un `.md` à côté de chaque PDF. Options en plus du mode unique :

```
  --exclude-glob <motif>   motif d'exclusion, répétable
  --include-hidden         inclure fichiers et répertoires cachés (défaut : non)
  --follow-symlinks        suivre les liens symboliques (défaut : non)
  --force                  retraiter même si le .md est à jour
  --max-batch-items <n>    taille max d'un lot logique
  --max-batch-bytes <n>    taille max approximative du JSONL avant rotation
  --poll-interval <durée>  fréquence d'interrogation des jobs batch
  --table-format <fmt>     markdown (défaut)
  --dry-run                découverte et planification sans soumission
  --write-sidecar-json     persister la réponse OCR dans <fichier>.ocr.json (P1, défaut : non)
```

### 4.3 Reprise

```
pdf2md resume <répertoire>
```

Relit `.pdf2md/inflight.json`, poll si besoin, récupère, écrit les `.md`, puis nettoie le journal.

## 5. Architecture par couches

### 5.1 Moteur 1-PDF (interface backend)

L'abstraction OCR est le pivot. Niveau par document, que tout client implémente :

```go
type Result struct {
    Markdown string
    Pages    int
}

type Options struct {
    Model       string
    TableFormat string
    Pages       string // P1
    Raw         bool
}

type Backend interface {
    Convert(ctx context.Context, path string, opt Options) (Result, error)
}
```

Capacité batch optionnelle, en plus, implémentée seulement par les backends qui savent la faire :

```go
type Job struct {
    CustomID string // identifiant stable rattaché à un chemin PDF
    Path     string
}

type BatchBackend interface {
    Backend
    SubmitBatch(ctx context.Context, jobs []Job, opt Options) (BatchHandle, error)
    PollBatch(ctx context.Context, h BatchHandle) (BatchStatus, error)
    FetchResults(ctx context.Context, h BatchHandle) ([]Result, error)
}
```

Sélection par nom via un petit registre (`--backend`), point d'extension pour les futurs clients
(autre fournisseur cloud, self-host OCR 4, PaddleOCR, liteparse local) :

```go
// internal/ocr/registry.go
func New(name string, cfg Config) (Backend, error) // map nom -> fabrique
```

Ajouter un client OCR = un fichier qui satisfait `Backend` (et éventuellement `BatchBackend`),
plus une entrée dans le registre. Aucun changement ailleurs.

### 5.2 Orchestration scan

L'orchestrateur choisit la voie selon les capacités du backend :

- backend `BatchBackend` disponible : voie batch (économique, recommandée pour Mistral) ;
- sinon : appels `Convert` concurrents via un worker pool borné.

Conséquence : un futur client OCR sans API batch fonctionne quand même en mode `scan`, sans
l'optimisation batch.

### 5.3 Layout

```
cmd/pdf2md/main.go          dispatch (fichier | scan | resume), flags, run() -> error
internal/ocr/ocr.go         Backend, BatchBackend, Result, Options, types batch
internal/ocr/registry.go    sélection par nom (--backend), point d'extension
internal/ocr/mistral.go     client Mistral : Convert (sync) + BatchBackend, base-URL configurable
internal/clean/clean.go     fusion des pages + normalisation conservative (repris de pinakes)
internal/discovery/walk.go  scan récursif *.pdf, exclusions, skip mtime
internal/batch/batch.go     orchestration batch générique (via BatchBackend) + journal inflight
internal/atomic/write.go    écriture temp + rename
internal/dotenv/            chargeur .env (en place)
.env.example                MISTRAL_API_KEY=  (en place)
specs/mistral/              copies locales de la doc Mistral OCR (référence d'implémentation)
```

## 6. Détection « déjà traité » (mtime, façon make)

Un PDF est sauté si, et seulement si :

1. le `.md` voisin existe ;
2. il est non vide ;
3. il n'est pas plus ancien que le PDF (`mtime(.md) >= mtime(.pdf)`).

Aucune empreinte n'est stockée, aucun fichier caché d'index. `--force` retraite tout. `--dry-run`
affiche le classement (à traiter / sauté) sans soumettre.

Limite assumée : un PDF remplacé par une copie de mtime antérieure ne serait pas détecté comme
changé. Cas rare, accepté au profit de la simplicité. Une détection par SHA-256 reste possible en
palier ultérieur si le besoin apparaît.

## 7. Reprise batch (journal transitoire)

Le seul état non reconstructible est le `batch_job_id` d'un job en vol. À la soumission, on écrit
atomiquement `.pdf2md/inflight.json` à la racine du scan :

```json
{
  "tool_version": "0.1.0",
  "model": "mistral-ocr-latest",
  "base_url": "https://api.mistral.ai",
  "jobs": [
    {
      "batch_job_id": "...",
      "input_file_id": "...",
      "mapping": { "doc::<id>": "/chemin/abs/vers/report.pdf" }
    }
  ]
}
```

Le fichier est supprimé dès que tous les `.md` du ou des lots sont écrits. Ce n'est pas une base
d'état persistante : il n'existe que le temps d'un batch en vol. `resume <dir>` le relit, poll les
jobs non terminaux, télécharge les sorties, écrit les `.md` manquants, puis nettoie.

Si `inflight.json` est absent, `resume` ne fait rien (no-op informatif). Si un `scan` trouve un
`inflight.json` au démarrage, il tente d'abord de consommer les jobs en vol (équivalent d'un
`resume` implicite) avant de planifier de nouveaux lots, ce qui évite de repayer un batch déjà
soumis. Cette reprise implicite est sautée si `--force` est passé.

## 8. Flux de traitement (mode scan)

```
scan(root)
  -> walk récursif *.pdf (insensible à la casse), exclusions, skip hidden/symlinks par défaut
  -> classer chaque PDF : à_traiter (nouveau ou stale par mtime) | sauté
  -> bâtir le JSONL : 1 ligne par PDF
        custom_id = doc::<id stable dérivé du chemin>
        body = { model, document: { type: document_url, document_url: data:...base64 },
                 table_format: markdown, include_image_base64: false }
  -> découper en lots bornés (--max-batch-items / --max-batch-bytes)
  -> pour chaque lot : upload JSONL (purpose=batch) ; créer job /v1/ocr ; écrire inflight.json
  -> poll avec backoff jusqu'à état terminal ; télécharger la sortie
  -> mapper chaque ligne de sortie par custom_id -> chemin PDF
  -> fusionner pages[].markdown ; nettoyer ; écrire <fichier>.md (atomique)
  -> supprimer inflight.json ; résumé + code de sortie
```

Mode fichier unique : même moteur, mais `Convert` synchrone, sans JSONL ni journal, puis écriture
de `<fichier>.md`.

## 9. Rendu Markdown (conservateur)

Source de vérité : le champ `pages[].markdown` renvoyé par l'API OCR, qui est déjà la
représentation structurée la plus fidèle. On préserve plutôt que de surcorriger.

Fusion des pages :

- concaténer dans l'ordre ;
- exactement deux sauts de ligne entre pages ;
- pas de réinjection de numéro de page ;
- séparateur `<!-- page: N -->` optionnel pour debug, désactivé par défaut.

Normalisation minimale (toujours, sauf `--raw`) :

- CRLF vers LF ;
- suppression des espaces de fin de ligne ;
- réduction des séquences de plus de 2 lignes vides à 2 ;
- normalisation des espaces insécables quand cela ne casse pas un tableau ;
- préservation de l'intégrité des blocs de code, listes et tableaux Markdown.

Normalisation avancée (activée par défaut, désactivable par `--raw`) :

- dé-césure de fin de ligne hors tableau ;
- fusion prudente des paragraphes cassés artificiellement.

Ces corrections doivent rester conservatrices pour ne pas détériorer tableaux, citations,
références ou textes académiques.

Note sur la référence : `~/Sources/Repos/atelier/pinakes/internal/convert/clean.go` (`cleanPDFText`)
existe et nettoie la sortie brute de `pdftotext`/`lit` (découpe par form-feed, strip
en-têtes/pieds, rejoin de tous les paragraphes). Elle convient au backend local liteparse (P1),
pas au chemin Mistral : appliquée à du Markdown déjà structuré, sa re-jointure agressive écraserait
tableaux, listes et titres. Le paquet `internal/clean` du chemin Mistral reste donc minimal et
conservateur ; seule l'idée de dé-césure en fin de ligne est empruntée.

Tableaux : `table_format=markdown` par défaut. Un tableau syntaxiquement invalide est conservé tel
quel (fidélité maximale), jamais réinventé.

Images : `include_image_base64=false` par défaut (poids et stockage).

## 10. Client Mistral

Une seule implémentation, base-URL configurable (`--base-url` / `MISTRAL_BASE_URL`, défaut API
publique) pour pointer vers un endpoint self-host OCR 4 compatible sans refonte. `net/http` +
`encoding/json` de la stdlib, pas de SDK lourd.

Opérations encapsulées :

- OCR synchrone (`/v1/ocr` process) pour le mode fichier unique ;
- upload de fichier batch (purpose=batch) ;
- création et suivi de job batch (endpoint `/v1/ocr`) ;
- téléchargement et parsing du fichier de sortie batch.

Client HTTP : timeout global explicite, user-agent versionné, propagation du `context` pour
l'annulation, retry conditionnel (timeout, 5xx) avec backoff exponentiel + jitter, limite sur la
taille de réponse.

Faits d'API (à revérifier sur les copies locales de `specs/mistral/` au moment d'implémenter) :

- modèle par défaut : `mistral-ocr-latest` ; OCR 4 disponible comme `mistral-ocr-4-0` ; snapshots
  datés possibles (ex. `mistral-ocr-2512`) ;
- endpoint OCR : `/v1/ocr` ;
- paramètres exposés au minimum : `model`, `document` (`document_url` ou `image_url`),
  `table_format`, `include_image_base64` ; autres disponibles (`bbox`, `document_annotation`,
  `image_limit`, `min_size`, `pages`) hors P0 ;
- mode batch : fichier JSONL (une requête par ligne, `custom_id` + `body`), upload purpose=batch,
  job batch créé sur l'endpoint OCR, récupération du fichier de sortie une fois terminé.

## 11. Secrets via `.env`

Conformément à la règle « tout nouveau projet Go » :

1. Paquet `internal/dotenv` copié (parseur `KEY=VALUE`, commentaires `#`, préfixe `export`,
   guillemets retirés), pas de dépendance. En place.
2. L'environnement réel l'emporte : `dotenv.Load` ne définit une clé que si elle est absente.
3. `.env` absent = no-op silencieux. Flag `--env`, défaut `./.env`.
4. Lecture via `os.Getenv` après `dotenv.Load`. Secret manquant pour un backend demandé
   explicitement = erreur claire ; sinon avertissement et repli.
5. `.env` gitignoré ; `.env.example` committé (clés vides). En place.

Variables : `MISTRAL_API_KEY` (clé), `MISTRAL_BASE_URL` (endpoint, optionnel).

Le binaire ne journalise jamais la clé API, le base64 des PDF, ni des extraits documentaires
complets en niveau normal. Logs limités aux métadonnées : chemin, taille, hash raccourci, états,
identifiants batch.

## 12. Erreurs et codes de sortie

Une erreur sur un document ne fait pas tomber le run : le document est marqué en erreur, le lot
continue, un `<fichier>.ocr.err.txt` optionnel est écrit (P1).

Classement des erreurs :

- retryable : timeout, HTTP 5xx, batch interrompu, sortie temporairement indisponible (backoff
  exponentiel + jitter, nombre d'essais borné) ;
- non retryable : PDF illisible, permissions, payload invalide persistant, réponse irrécupérable.

Codes de sortie :

- `0` : succès complet, ou succès avec uniquement des fichiers sautés ;
- `1` : erreur fatale globale ;
- `2` : succès partiel, au moins un document en erreur.

## 13. Observabilité

Logs structurés `slog` (texte en P0, JSON en P1 via `--log-format`). Événements : `scan_started`,
`pdf_discovered`, `pdf_skipped_uptodate`, `batch_file_created`, `batch_job_submitted`,
`batch_job_polled`, `batch_job_completed`, `ocr_result_attached`, `markdown_written`,
`document_failed`, `run_summary`. Résumé final : nombre de PDF découverts, sautés, soumis, réussis,
échoués.

## 14. Cas limites

Comportement explicite attendu pour : PDF vide ; PDF protégé par mot de passe ; collision
`foo.pdf` / `foo.md` préexistant écrit à la main (le mtime tranche ; `--force` pour écraser) ;
`.md` présent mais plus ancien que le PDF (retraité) ; job batch réussi partiellement ; sortie
batch contenant une erreur pour certains `custom_id` ; `inflight.json` orphelin (repris ou ignoré
proprement).

## 15. Paliers

P0 :

- mode fichier unique (`Convert` sync, écriture `<fichier>.md` à côté) ;
- `scan <dir>` en batch Mistral, skip mtime, écriture atomique ;
- interface `Backend` + `BatchBackend` + registre (modularité OCR posée) ;
- nettoyage conservateur ;
- journal `inflight.json` + `resume` ;
- base-URL configurable ;
- résumé + codes de sortie ; logs `slog` texte.

P1 :

- backend local liteparse (mode fichier unique, repli sans clé, exec `lit`), à reprendre de
  `~/Sources/Repos/atelier/pinakes/internal/convert/ocr.go` (`OCR`, `OCRAvailable`) et
  `clean.go` (`cleanPDFText`) ;
- conversion Markdown vers AsciiDoc, dans une spec dédiée à venir (forme à brainstormer : option
  `--to asciidoc` sur `pdf2md`, ou outil frère `md2adoc` réutilisable hors PDF ; comme l'OCR rend
  déjà du Markdown, l'AsciiDoc est une post-conversion déterministe en aval du nettoyage) ;
- `--pages` ; `status` / `verify` ; sidecar `.ocr.json` ; `.ocr.err.txt` ; logs JSON ;
  score qualité heuristique non bloquant.

P2 :

- autres clients OCR cloud ; dedup inter-répertoires par hash de contenu ; cache OCR partagé ;
  mode watch sur répertoire ; autres formats d'entrée (images, DOCX) ; détection scanné/propre
  pour court-circuiter l'OCR ; suppression avancée d'en-têtes et pieds de page.

## 16. Tests

Unitaires :

- normalisation et dé-césure (préservation des tableaux, listes, blocs de code) ;
- discovery (skip mtime, exclusions glob, hidden, symlinks) ;
- JSONL déterministe et mapping `custom_id` vers chemin ;
- parsing de la sortie batch ;
- écriture atomique ;
- reprise depuis `inflight.json`.

Intégration :

- client Mistral via `httptest` (cycle sync et cycle batch complet : upload, create, poll, fetch) ;
- scan d'un arbre temporaire réel ;
- re-run sans changement : aucun retraitement ;
- PDF modifié (mtime postérieur) : retraitement ciblé seulement ;
- cohérence des `.md` écrits avec les sorties simulées.

Backends testés par injection (client HTTP injectable ou serveur `httptest` pour `mistral`,
`execCommand` substituable pour `local` en P1), sur le modèle des tests de
`pinakes/internal/convert`.

## 17. Conventions

Go idiomatique + KISS, stdlib avant dépendance, écritures atomiques. `go build ./...`,
`go test ./...`, `go vet ./...`. La génération du JSONL reste déterministe.
