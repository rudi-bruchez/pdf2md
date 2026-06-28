# pdf2md : corrections costaud F1-F12 (revue xhigh)

Date : 2026-06-28
Statut : design validé en brainstorm, prêt pour le plan d'implémentation.

Corrections des douze findings de la revue de code xhigh, listés dans
`docs/superpowers/2026-06-28-revue-findings-backlog.md`. Trois décisions de
conception ont été verrouillées : F7 accepte des pages 1-based converties en
0-based, F1 parse la sortie batch en streaming, F3 échoue immédiatement sur un
motif glob invalide. Aucune dépendance tierce ; commentaires et chaînes en
français ; la clé API et les payloads base64 ne sont jamais journalisés.

## 1. Périmètre

Les douze findings F1-F12. Hors périmètre : tout le reste du backlog déjà
traité en P2 (orchestration batch), et les évolutions futures (AsciiDoc, Files
API). Aucune refonte au-delà des corrections décrites.

## 2. Perte de données / diagnostic

### F1. Sortie batch en streaming (plus de troncature 64 Mo)

`internal/ocr/mistral.go`. La troncature vient de `doJSON` (l.153,
`io.ReadAll(io.LimitReader(resp.Body, 64<<20))`) qui plafonne tout le
téléchargement à 64 Mo ; `FetchResults` passe par `doJSON`, donc la sortie
JSONL d'un gros batch est coupée silencieusement.

Correctif :

- nouvelle méthode `doStream(ctx, method, path string, body []byte)
  (*http.Response, error)` : exécute la requête, vérifie le statut (lit un
  extrait borné à 1 Mo du corps sur non-2xx pour le message d'erreur, ferme le
  corps), et renvoie la réponse ouverte pour lecture en flux ; l'appelant DOIT
  fermer `resp.Body`.
- `FetchResults` appelle `doStream` sur `/v1/files/<id>/content`, `defer
  resp.Body.Close()`, et passe `resp.Body` à `parseBatchOutput`.
- `parseBatchOutput` prend désormais un `io.Reader` (au lieu de `[]byte`) et
  scanne ligne à ligne avec un buffer par-ligne généreux
  (`sc.Buffer(make([]byte, 0, 1<<20), 64<<20)`, déjà présent). Le plafond
  64 Mo devient une borne PAR LIGNE (un document, images base64 incluses), pas
  par sortie complète ; mémoire bornée, aucune troncature de l'ensemble.

`doJSON` et son `LimitReader` 64 Mo restent inchangés pour les autres réponses
JSON (petites : statut, création de job, upload).

### F2. Message d'erreur réel par document dans le batch

`internal/ocr/mistral.go` (`parseBatchOutput`). Quand une ligne a
`error == nil` mais `response.status_code` non-2xx, le corps réel est
aujourd'hui décodé en `ocrResponse` vide puis ignoré (cas `default` :
« réponse batch sans corps exploitable »).

Correctif : typer `response.body` en `json.RawMessage` et `response.status_code`
en `int`. Sur 2xx, décoder le `RawMessage` en `ocrResponse` puis
`resultFromOCR`. Sur non-2xx, `BatchResult.Err = fmt.Sprintf("HTTP %d : %s",
statusCode, snippet(body))` (le `snippet` borne déjà à 300 octets). On capture
ainsi le diagnostic réel (rate-limit, payload invalide) sans jamais logger la
clé ni le payload d'entrée.

### F6. Résultat OCR vide compté comme échec (pas de `.md` dégénéré)

Chemins d'écriture (`cmd/pdf2md`). Un markdown OCR vide produit aujourd'hui un
`.md` d'1 octet (`clean.Render("")` => `"\n"`), figé comme traité par
`NeedsProcessing`.

Correctif : avant d'écrire, si le markdown rendu est vide après `TrimSpace`, le
document est compté `failed` avec un `.ocr.err.txt` (« résultat OCR vide »), et
aucun `.md` n'est écrit. Le PDF reste donc sans `.md` et sera re-tenté au
prochain scan. Appliqué aux trois chemins :

- `runFile` (mode fichier unique) : renvoie une erreur claire, n'écrit pas de
  `.md` (ni stdout vide).
- `writeResults` (batch et reprise, chemin partagé) : `writeErrorFile` +
  `failed++` + `continue`, par document.

`NeedsProcessing` n'est pas modifié (la non-écriture du `.md` suffit).

## 3. Robustesse

### F3. Motif `--exclude-glob` invalide = échec immédiat

`internal/discovery/walk.go`. Aujourd'hui `excluded` ignore l'erreur de
`filepath.Match` ; un motif invalide (`[draft`) n'exclut rien et le fichier
part à l'OCR cloud sans avertissement (coût, confidentialité).

Correctif : au début de `Walk`, valider chaque motif via `filepath.Match(g,
"")` ; sur `ErrBadPattern`, renvoyer une erreur claire (`motif --exclude-glob
invalide %q : %w`) avant tout parcours. `excluded` peut alors continuer à
ignorer l'erreur (les motifs sont déjà validés). L'erreur remonte par `Walk`
puis `runScan` puis `dispatch` (code 1).

### F4. SIGTERM géré

`cmd/pdf2md/main.go` (`main`). Le commentaire annonce SIGINT/SIGTERM mais
`signal.NotifyContext(ctx, os.Interrupt)` n'enregistre que SIGINT.

Correctif : `signal.NotifyContext(context.Background(), os.Interrupt,
syscall.SIGTERM)` (ajout de l'import `syscall`). Un SIGTERM annule alors
proprement le contexte et exécute les `defer`.

### F5. Sidecar sans échappement HTML

`internal/sidecar/sidecar.go` (`JSON`). `json.MarshalIndent` échappe `<`/`>`/`&`
du markdown.

Correctif : `bytes.Buffer` + `json.NewEncoder`, `SetEscapeHTML(false)`,
`SetIndent("", "  ")`, `Encode(d)`. Note : `Encoder.Encode` ajoute un saut de
ligne final (différence bénigne avec `MarshalIndent`) ; les tests en tiendront
compte.

### F7. `--pages` 1-based converti en 0-based

`cmd/pdf2md/main.go`. L'API est 0-based ; le libellé donne des exemples
1-based. Décision : l'utilisateur écrit du 1-based (intuitif), pdf2md convertit
en interne.

Correctif : fonction `pagesToZeroBased(s string) (string, error)`. Découpe sur
les virgules ; chaque jeton est `N`, `N-M`, `N-` ou `-M`. Chaque numéro 1-based
est décrémenté de 1 ; un numéro `< 1` ou non numérique est rejeté avec une
erreur claire. Exemples : `1-10` => `0-9`, `3` => `2`, `5-` => `4-`, `-10` =>
`-9`. Appliquée dans le chemin mode fichier unique (seul mode où `--pages`
existe) après le parsing : si `opt.pages != ""`, convertir et remplacer ;
erreur => code 1. Le libellé `--pages` (déjà « ex. 1-10, 3, 5- ») devient exact.

### F8. `nbPages` renvoie 0 pour une sortie vide

`internal/ocr/local.go` (`nbPages`). `strings.Count(out,"\f")+1` renvoie 1 même
pour une sortie vide.

Correctif : renvoyer 0 quand `len(raw) == 0` (ou sortie blanche après
`TrimSpace`), sinon le compte actuel.

## 4. Nettoyage

### F9. sha256 sans relecture du PDF (portée réduite au chemin sync)

`internal/sidecar/sidecar.go`, `internal/ocr/ocr.go`, `internal/ocr/mistral.go`.
Aujourd'hui `sidecar.JSON` relit tout le PDF pour le hash, alors que les octets
ont déjà été lus pour le base64.

Correctif :

- ajouter `SourceSHA256 string` à `ocr.Result`.
- le chemin sync (`mistral.Convert`) lit les octets une seule fois (helper
  `readPDF`/`dataURIAndHash`), calcule le data-URI base64 ET le sha256, et
  remplit `Result.SourceSHA256`.
- `sidecar.JSON` utilise `res.SourceSHA256` s'il est non vide ; sinon il relit
  le fichier (`sha256File`) comme aujourd'hui.

Portée réduite assumée : le chemin batch ne threade pas le hash de la
soumission jusqu'au résultat (ce serait disproportionné pour un nettoyage), il
garde donc la relecture via le fallback. Le gain porte sur le mode fichier
unique (cas courant des gros documents en sync).

### F10. Flags communs factorisés

`cmd/pdf2md/main.go`. Neuf `flag.*Var` communs sont dupliqués entre
`parseFileFlags` et `parseScanFlags`.

Correctif : `registerCommonFlags(fs *flag.FlagSet, opt *options)` enregistrant
les flags partagés (`backend`, `model`, `base-url`, `env`, `log-format`, `raw`,
`quiet`/`q`, `write-sidecar-json`). Les deux fonctions l'appellent ; chacune
garde ses flags propres (`-o`/`pages`/`version` pour le fichier ;
`exclude-glob`/`include-hidden`/.../`batch-concurrency` pour le scan).

### F11. Défauts dupliqués factorisés

`internal/ocr` et `cmd/pdf2md/main.go`. `mistral-ocr-latest` et `markdown` sont
définis à plusieurs endroits.

Correctif : constantes exportées `ocr.DefaultModel = "mistral-ocr-latest"` et
`ocr.DefaultTableFormat = "markdown"`. Utilisées dans `ocrRequestBody`,
`SubmitBatch`, les défauts de flags (`parseFileFlags`/`parseScanFlags`) et
`ocrOptions`.

### F12. `stripExt` factorisé

`internal/discovery/walk.go`. `MarkdownPath`/`SidecarPath`/`ErrorPath` répètent
`strings.TrimSuffix(p, filepath.Ext(p))`.

Correctif : helper privé `stripExt(p string) string`, utilisé par les trois.

## 5. Architecture (fichiers touchés)

- `internal/ocr/ocr.go` : champ `Result.SourceSHA256` (F9) ; consts
  `DefaultModel`, `DefaultTableFormat` (F11).
- `internal/ocr/mistral.go` : `doStream` + `FetchResults` + `parseBatchOutput`
  streaming (F1) ; capture d'erreur batch (F2) ; lecture unique + sha256 dans
  `Convert` (F9) ; usage des consts (F11).
- `internal/sidecar/sidecar.go` : encodeur sans échappement HTML (F5) ; usage de
  `Result.SourceSHA256` (F9).
- `internal/discovery/walk.go` : validation des globs dans `Walk` (F3) ;
  `stripExt` (F12).
- `internal/ocr/local.go` : `nbPages` => 0 si vide (F8).
- `cmd/pdf2md/main.go` : `syscall.SIGTERM` (F4) ; `pagesToZeroBased` + câblage
  (F7) ; `registerCommonFlags` (F10) ; usage des consts (F11).
- `cmd/pdf2md/scan.go` (`writeResults`) et `runFile` : garde résultat vide (F6).

## 6. Tests

- F1 : `parseBatchOutput` sur un `io.Reader` (ex. `strings.NewReader` de
  plusieurs lignes JSONL) renvoie tous les résultats ; une entrée plus grande
  que l'ancienne borne 64 Mo n'est pas tronquée (test avec un reader synthétique
  de N lignes ; vérifier que toutes ressortent sans charger 64 Mo réels :
  utiliser un nombre de lignes, pas la taille). Adapter les tests existants
  (`[]byte` => `bytes.NewReader`).
- F2 : une ligne avec `response.status_code = 429` et un corps non vide donne un
  `BatchResult.Err` contenant « HTTP 429 » et un extrait du corps ; une ligne
  2xx décode normalement.
- F6 : un résultat dont `Markdown` est vide (ou blanc) ne crée pas de `.md`,
  écrit un `.ocr.err.txt`, et compte `failed` (batch via `writeResults` ;
  fichier unique via `runFile` renvoyant une erreur sans `.md`).
- F3 : `Walk` avec un motif `[draft` renvoie une erreur `ErrBadPattern` claire ;
  un motif valide continue de fonctionner.
- F4 : couvert structurellement (enregistrement de `syscall.SIGTERM`) ; pas de
  test de signal portable requis, vérification par revue.
- F5 : un markdown contenant `<`, `>`, `&` ressort tel quel dans le sidecar (pas
  de `&lt;`).
- F7 : `pagesToZeroBased` : `"1-10"`=>`"0-9"`, `"3"`=>`"2"`, `"5-"`=>`"4-"`,
  `"-10"`=>`"-9"`, `"1,3,5-7"`=>`"0,2,4-6"` ; `"0"` et `"abc"` => erreur.
- F8 : `nbPages([]byte{})` == 0 ; `nbPages("a\fb")` == 2.
- F9 : `Result.SourceSHA256` non vide court-circuite la relecture (sidecar
  contient ce hash) ; vide => fallback relit le fichier.
- F10 : un flag commun (ex. `--model`) reste parsé identiquement en mode fichier
  et en mode scan après factorisation (tests de parsing existants + un cas
  ciblé).
- F11 : les défauts de modèle/table_format proviennent des consts (vérifié par
  un test que le défaut de `ocrOptions`/`ocrRequestBody` égale `ocr.DefaultModel`
  / `ocr.DefaultTableFormat`).
- F12 : `MarkdownPath`/`SidecarPath`/`ErrorPath` inchangés en comportement
  (tests existants suffisent ; ajouter un cas avec un chemin sans extension).

## 7. Critères d'acceptation

1. F1 : une sortie batch multi-lignes plus grande que 64 Mo est entièrement
   parsée (aucun document manquant), en mémoire bornée.
2. F2 : un document en échec dans le batch porte le code HTTP et un extrait du
   corps d'erreur réel dans son `.ocr.err.txt`.
3. F6 : un résultat OCR vide ne produit jamais de `.md` ; il est compté `failed`
   avec un `.ocr.err.txt` et re-tenté au scan suivant.
4. F3 : un `--exclude-glob` invalide arrête le run avec une erreur claire, avant
   tout envoi cloud.
5. F4 : un SIGTERM annule proprement (contexte annulé, `defer` exécutés).
6. F5 : le sidecar ne contient pas d'entités HTML échappées.
7. F7 : `--pages 1-10` traite les pages 1 à 10 (converti en `0-9`) ; `--pages 0`
   est rejeté.
8. F8 : une sortie locale vide donne `page_count: 0`.
9. F9 : en mode fichier unique, le PDF n'est lu qu'une fois pour le base64 et le
   hash (sidecar identique).
10. F10/F11/F12 : aucune duplication des flags communs, des défauts
    modèle/table_format, ni de `stripExt` ; comportement inchangé, tests verts.
