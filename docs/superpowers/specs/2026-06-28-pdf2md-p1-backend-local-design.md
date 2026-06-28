# pdf2md P1 : backend OCR local (liteparse / Tesseract)

Date : 2026-06-28
Statut : design validé en brainstorm, prêt pour le plan d'implémentation.

Ajouter un backend OCR local hors-ligne, sans clé API, qui délègue au binaire `lit` (liteparse,
Tesseract en interne), et activer l'auto-sélection du backend annoncée au P0 (mistral si clé, sinon
repli local avec avertissement). Le backend local reprend l'implémentation de référence de
`~/Sources/Repos/atelier/pinakes/internal/convert/` (`ocr.go`, `clean.go`).

## 1. Portée

- Nouveau backend `local`, un `ocr.Backend` (pas un `BatchBackend`), enregistré dans le registre OCR.
- Mode fichier unique seulement : `lit` ne fait pas de traitement par lot, et le mode scan exige un
  `BatchBackend`. `scan --backend local` continue d'échouer clairement (message batch existant).
- Auto-sélection du backend par défaut et avertissement de repli.
- Reprise fidèle du nettoyage de texte OCR brut (`cleanPDFText`) depuis pinakes.

Hors périmètre (reste P2) : faire fonctionner le backend local en mode scan via un pool d'appels
`Convert` concurrents (évoqué au P0, jamais implémenté). Le mode scan reste batch-Mistral.

## 2. Sélection du backend

Le flag `--backend <nom>` existe déjà dans les deux modes (fichier unique et scan). Aujourd'hui
seul `mistral` est enregistré ; ce design ajoute `local`.

La logique de sélection est extraite dans un helper pur, testable :

```go
// selectBackend choisit le backend selon le flag explicite et la présence d'une
// clé. warn indique qu'un repli a eu lieu (à signaler sur stderr).
func selectBackend(explicit string, hasKey bool) (name string, warn bool)
```

Table de décision :

| `--backend` | clé Mistral | résultat | avertissement |
|-------------|-------------|----------|---------------|
| (vide)      | présente    | `mistral` | non |
| (vide)      | absente     | `local`   | oui |
| `mistral`   | présente    | `mistral` | non |
| `mistral`   | absente     | `mistral` | non (erreur ensuite à la construction) |
| `local`     | quelconque  | `local`   | non |

`buildBackend` appelle `selectBackend`, émet un `slog.Warn` quand `warn` est vrai (par exemple
« MISTRAL_API_KEY absente, repli sur l'OCR local lit »), puis construit le backend nommé via le
registre. Le libellé d'aide du flag `--backend`, aujourd'hui « mistral (défaut) » (périmé), devient
« mistral | local (défaut : auto) » dans les deux parsers.

## 3. Le backend local

`internal/ocr/local.go` :

- `newLocal(cfg Config) (Backend, error)` : enregistré comme `local` via `init()`. Vérifie la
  présence de `lit` dans le PATH (`exec.LookPath`) ; absent, renvoie une erreur claire (« binaire
  lit (liteparse) absent du PATH »). Les champs `Config` liés au cloud (APIKey, BaseURL) sont
  inutilisés.
- `Convert(ctx, path, opt) (Result, error)` :

```
lang := opt.Lang ; si vide -> "fra"
out := exec lit parse <path> --format text --ocr-language <lang> -q   (stdout capturé)
si opt.Raw : Result{Markdown: string(out),               PageCount: nbPages(out)}
sinon      : Result{Markdown: string(cleanPDFText(out)), PageCount: nbPages(out)}
```

- `Result.Pages` (détail par page) reste nil : la sortie texte de `lit` est fusionnée, sans
  structure par page. `nbPages` compte les sections séparées par le form-feed `\f` (au moins 1).
- L'exécution passe par une variable de paquet `execCommand` (défaut `exec.CommandContext`),
  substituable dans les tests pour simuler `lit` sans l'installer. Un échec de `lit` renvoie une
  erreur enveloppée incluant la sortie d'erreur.

`opt.Lang` est un nouveau champ de `ocr.Options`, alimenté par `--lang` (défaut `fra`). Le backend
Mistral l'ignore.

## 4. Nettoyage du texte OCR brut

`internal/ocr/local_clean.go` reprend fidèlement, depuis
`~/Sources/Repos/atelier/pinakes/internal/convert/clean.go` : `cleanPDFText`, `headerLines`,
`isPageNumber`, `rejoinParagraphs`, `endsHyphenatedWord`, `startsLower`. C'est le nettoyage agressif
adapté au texte OCR brut : découpe par `\f`, suppression des en-têtes/pieds récurrents et des
numéros de page isolés, dé-césure, re-jointure des paragraphes (une ligne par paragraphe, ligne vide
entre paragraphes).

Ce nettoyage est distinct de `internal/clean.Render` (conservateur, pour le markdown déjà structuré
de Mistral). Le `clean.Render` de l'orchestration s'applique ensuite à la sortie du backend local
sans dommage : sur du texte déjà rejoint et dé-césuré, il ne fait qu'une normalisation d'espaces
idempotente. Le flag `--raw` court-circuite `cleanPDFText` (texte brut renvoyé tel quel) ; le
`clean.Render(raw=true)` en aval reste minimal.

## 5. Architecture (fichiers)

- `internal/ocr/local.go` (nouveau) : `newLocal`, `local.Convert`, `runLit` (via `execCommand`),
  `nbPages`.
- `internal/ocr/local_clean.go` (nouveau) : `cleanPDFText` et aides (reprise pinakes).
- `internal/ocr/ocr.go` : champ `Lang string` ajouté à `Options`.
- `cmd/pdf2md/main.go` : `selectBackend`, `buildBackend` appelant `selectBackend` + `slog.Warn` de
  repli ; `ocrOptions` mappe `opt.lang` vers `Options.Lang` ; libellés d'aide `--backend` mis à jour.

## 6. Gestion d'erreurs

- `--backend local` (ou auto vers local) avec `lit` absent du PATH : erreur claire à la construction.
- Auto sans clé et sans `lit` : erreur explicite (« ni clé Mistral ni binaire lit disponibles »),
  émise quand la construction du backend local échoue après le repli.
- Échec d'exécution de `lit` : erreur enveloppée avec la sortie d'erreur de `lit`.
- `scan --backend local` : erreur batch existante inchangée (le local n'est pas un `BatchBackend`).

## 7. Tests

Unitaires (`internal/ocr`) :

- `cleanPDFText` : cas repris de pinakes (suppression d'en-têtes répétés sur plusieurs pages,
  re-jointure des paragraphes, dé-césure, numéros de page isolés retirés).
- `local.Convert` : `execCommand` substitué par un faux `lit` renvoyant un texte connu (avec `\f` et
  en-têtes répétés), on vérifie le markdown nettoyé et `PageCount` ; un faux `lit` qui échoue donne
  une erreur enveloppée ; le mode `--raw` renvoie le texte brut.
- disponibilité : `newLocal` enregistré comme `local` ; le chemin d'erreur « lit absent » est
  couvert via une variable `lookPath` substituable (ou un skip si `lit` est réellement présent).

Unitaires (`cmd/pdf2md`) :

- `selectBackend` : la table de décision complète (vide/mistral/local croisé avec clé présente ou
  absente), vérifiant le nom choisi et le drapeau d'avertissement.

## 8. Critères d'acceptation

1. `pdf2md fichier.pdf --backend local` produit un `.md` via `lit`, sans clé API.
2. Sans clé et sans `--backend`, l'outil bascule sur `local` avec un avertissement sur stderr ; avec
   clé, il reste sur `mistral`.
3. `--backend local` avec `lit` absent du PATH échoue avec un message clair.
4. `scan --backend local` échoue avec le message « ne supporte pas le mode batch » existant.
5. La sortie du backend local est nettoyée (en-têtes répétés retirés, paragraphes rejoints) ; `--raw`
   renvoie le texte brut.
6. Les libellés d'aide de `--backend` mentionnent `local`.
