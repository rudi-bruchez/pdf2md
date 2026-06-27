# pdf2md P1 : complétions CLI (pages, logs JSON, sidecar, fichier d'erreur)

Date : 2026-06-28
Statut : design validé en brainstorm, prêt pour le plan d'implémentation.

Compléter la surface CLI esquissée au P0 : finir `--pages`, ajouter `--log-format text|json`,
ajouter `--write-sidecar-json` (sidecar `.ocr.json` normalisé), et écrire un `.ocr.err.txt` à côté
d'un document échoué en mode scan.

## 1. Portée

Un seul lot, quatre compléments indépendants mais cohérents (options CLI et observabilité) :

- `--pages` : déjà câblé pour le mode fichier unique, à finaliser (libellé + test) ;
- `--log-format text|json` : configurer le handler `slog` au démarrage ;
- `--write-sidecar-json` : écrire un sidecar `.ocr.json` normalisé, désactivé par défaut ;
- `.ocr.err.txt` : diagnostic à côté d'un document échoué en scan.

Hors périmètre (restent P1/P2 séparés) : backend local liteparse, conversion Markdown vers AsciiDoc,
`status`/`verify`, score qualité, parallélisation des lots.

## 2. `--pages` (finalisation)

Le flag `--pages` du mode fichier unique passe déjà par `ocrOptions` jusqu'au backend Mistral, qui
envoie `pages` dans le corps de requête OCR quand la valeur est non vide. Reste :

- retirer la mention « (P1) » du libellé d'aide ;
- ajouter un test vérifiant que `ocrRequestBody` inclut `pages` quand renseigné et l'omet sinon.

`--pages` n'est pas ajouté au mode scan : une plage de pages appliquée à des PDF hétérogènes n'a pas
de sens. Le comportement (fichier unique seulement) est documenté dans le libellé.

## 3. `--log-format text|json`

- Nouveau flag sur les deux modes (fichier unique et scan), défaut `text`.
- Au démarrage, avant d'exécuter, configurer le logger par défaut : `slog.SetDefault(slog.New(h))`
  où `h` est un `slog.NewTextHandler(os.Stderr, …)` ou `slog.NewJSONHandler(os.Stderr, …)` selon la
  valeur.
- Valeur autre que `text` ou `json` : erreur claire, code de sortie 1.
- L'événement `run_summary` existant se rend alors dans le format choisi. Aucun nouveau champ
  sensible ; la clé API et le base64 ne sont jamais journalisés (inchangé).

## 4. `--write-sidecar-json` (`.ocr.json`)

### Extension de `ocr.Result`

`ocr.Result` ne porte aujourd'hui que le markdown fusionné et un compteur. On l'étend pour porter la
structure par page, déjà disponible dans la réponse parsée :

```go
type Page struct {
    Index    int    `json:"index"`
    Markdown string `json:"markdown"`
}

type Result struct {
    Markdown  string // markdown fusionné (inchangé)
    PageCount int    // ex-champ Pages, renommé pour éviter la collision
    Pages     []Page // markdown par page, dans l'ordre
}
```

Le champ compteur `Pages int` est renommé `PageCount int` ; les consommateurs sont mis à jour.
`Convert` (mode sync) et `FetchResults` (mode batch) remplissent `Pages` à partir de la réponse OCR
déjà décodée (chaque page a `index` et `markdown`), triée par `index`.

### Contenu et écriture

Contenu normalisé, défini par l'outil (découplé du schéma Mistral) :

```json
{
  "pages": [{ "index": 0, "markdown": "…" }],
  "page_count": 1,
  "model": "mistral-ocr-latest",
  "source_sha256": "…"
}
```

- Écrit `<base>.ocr.json` à côté du PDF, de façon atomique, seulement en cas de succès et seulement
  si `--write-sidecar-json` est passé. Désactivé par défaut : le sidecar peut contenir du contenu
  documentaire sensible.
- `model` est le modèle effectif utilisé ; `source_sha256` est le SHA-256 du PDF source, calculé
  uniquement quand le sidecar est écrit (le P0 reste sinon sans hash).
- S'applique aux deux modes (fichier unique et scan).

## 5. `.ocr.err.txt`

- En mode scan, sur échec d'un document (`r.Err` non vide après mapping des résultats), écrire
  `<base>.ocr.err.txt` à côté du PDF, de façon atomique. Contenu : le message d'erreur et le chemin
  source. Toujours actif en scan (peu coûteux, aide au diagnostic), pas derrière un flag.
- Sur écriture réussie du `.md` d'un document, supprimer un éventuel `.ocr.err.txt` périmé (un
  document qui réussit ne doit pas garder un ancien diagnostic d'échec).
- Mode fichier unique : l'erreur remonte sur stderr avec le code 1 (inchangé) ; pas de fichier
  d'erreur, l'utilisateur la voit directement.

## 6. Architecture (fichiers touchés)

- `internal/ocr/ocr.go` : ajout du type `Page`, extension de `Result` (renommage `PageCount`, ajout
  `Pages []Page`).
- `internal/ocr/mistral.go` : `Convert` et `FetchResults` remplissent `Result.Pages` ; le parsing
  par page existe déjà (`ocrPage{Index, Markdown}`).
- `internal/sidecar/sidecar.go` (nouveau) : `func JSON(res ocr.Result, model, sourcePath string)
  ([]byte, error)` calcule le `source_sha256` (crypto/sha256) et sérialise la structure normalisée.
  Garde `cmd` mince et la logique testable isolément.
- `cmd/pdf2md/main.go` : flags `--log-format` et `--write-sidecar-json` ; configuration `slog` au
  démarrage ; écriture du sidecar et du `.ocr.err.txt` dans `runFile` et `writeResults` ; suppression
  du `.ocr.err.txt` périmé sur succès.

## 7. Gestion d'erreurs

- `--log-format` invalide : erreur, code 1.
- Échec d'écriture du sidecar `.ocr.json` : traité comme une erreur du document, au même titre que le
  `.md` (le document compte comme échoué).
- Échec d'écriture du `.ocr.err.txt` : best-effort, journalisé en avertissement, n'aggrave pas un
  chemin déjà en échec.

## 8. Tests

Unitaires :

- `ocrRequestBody` inclut `pages` quand la valeur est renseignée, l'omet sinon ;
- sélection du handler `slog` : `text` donne un `*slog.TextHandler`, `json` un `*slog.JSONHandler`,
  une valeur inconnue renvoie une erreur ;
- `sidecar.JSON` : pour un `Result` avec pages connues, un modèle et un fichier source temporaire de
  contenu connu, la sortie a la structure attendue et le `source_sha256` correct (comparé au hash
  calculé à part) ;
- `Result.Pages` est rempli en mode sync (`Convert` via httptest) et en mode batch (`FetchResults`
  via httptest), dans l'ordre des index.

Intégration (`cmd/pdf2md`, backend factice) :

- un document en échec en scan écrit `<base>.ocr.err.txt`, et un succès ultérieur le supprime ;
- avec `--write-sidecar-json`, un `.ocr.json` valide est écrit à côté de chaque PDF réussi ; sans le
  flag, aucun sidecar n'est écrit.

## 9. Critères d'acceptation

1. `--pages X` en mode fichier unique envoie `pages=X` à l'API ; le libellé ne mentionne plus « P1 ».
2. `--log-format json` rend `run_summary` en JSON, `text` en texte, une valeur inconnue échoue avec
   le code 1.
3. `--write-sidecar-json` écrit un `.ocr.json` normalisé valide (pages, page_count, model,
   source_sha256 correct) à côté de chaque PDF réussi, dans les deux modes ; désactivé par défaut.
4. Un document en échec en scan laisse un `.ocr.err.txt` ; un succès ultérieur le retire ; aucun
   secret (clé, base64) n'y figure.
5. L'extension de `ocr.Result` n'altère pas le comportement existant (markdown fusionné identique,
   tests P0 verts).
