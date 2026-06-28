# pdf2md : backlog de corrections (revue xhigh 2026-06-28)

Findings de la revue de code xhigh sur le code fusionné dans `main`. Ceux qui relèvent de
l'orchestration batch (runScan/runResume/journal) sont intégrés au design de parallélisation
(`2026-06-28-pdf2md-p2-batch-parallelisation-design.md` une fois écrit) et ne sont pas repris ici.
Ce document liste les corrections costaud restantes, à traiter dans une itération dédiée.

## Sérieux (perte de données ou de diagnostic)

### F1. Troncature 64 Mo de la sortie batch
`internal/ocr/mistral.go` (`doJSON`, ~l.153). `io.ReadAll(io.LimitReader(resp.Body, 64<<20))`
plafonne toute réponse à 64 Mo. `FetchResults` télécharge la sortie JSONL d'un batch ; au-delà de
64 Mo elle est tronquée sans erreur. Coupe en milieu de ligne, `parseBatchOutput` renvoie
`(nil, err)` et tous les résultats déjà décodés sont perdus ; coupe sur un `\n`, les documents en
queue manquent silencieusement (ni `.md`, ni comptés `failed`). Le défaut `--max-batch-bytes` est
100 Mo, donc une sortie >64 Mo est réaliste.
Correctif : ne pas plafonner le téléchargement de la sortie batch (ou plafond bien plus haut et
explicite), idéalement parser en streaming ligne à ligne depuis `resp.Body` sans tout charger.

### F2. Perte du message d'erreur réel par document dans le batch
`internal/ocr/mistral.go` (`parseBatchOutput`, ~l.336). Quand une ligne de sortie a
`rec.Error == nil` mais `rec.Response.StatusCode` non-2xx, le corps réel (décodé en `ocrResponse`
vide) est ignoré et le cas `default` écrit « réponse batch sans corps exploitable » dans
`.ocr.err.txt`. L'opérateur perd l'information utile (rate-limit, payload invalide).
Correctif : capturer le `status_code` et le corps brut (json.RawMessage) de la réponse non-2xx dans
`BatchResult.Err`.

## Robustesse et correction

### F3. `--exclude-glob` malformé n'exclut rien
`internal/discovery/walk.go` (`excluded`, ~l.73). `filepath.Match` ignore l'erreur ; un motif
invalide (`[draft`) renvoie `(false, ErrBadPattern)` jeté, donc le fichier n'est pas exclu et part à
l'OCR cloud (coût + confidentialité), sans avertissement.
Correctif : valider les motifs au démarrage (un `filepath.Match(g, "")` de contrôle) et échouer
clairement sur `ErrBadPattern`, ou propager l'erreur au lieu de la jeter.

### F4. SIGTERM non géré malgré le commentaire
`cmd/pdf2md/main.go` (`main`, ~l.50). Le commentaire annonce « SIGINT/SIGTERM » mais
`signal.NotifyContext(ctx, os.Interrupt)` n'enregistre que SIGINT. Un SIGTERM (orchestrateur, CI) tue
le process sans annulation propre ni exécution des `defer` (fichiers `.pdf2md-*.tmp` laissés).
Correctif : ajouter `syscall.SIGTERM` à `signal.NotifyContext`.

### F5. Sidecar `.ocr.json` échappé en HTML
`internal/sidecar/sidecar.go` (`JSON`, ~l.33). `json.MarshalIndent` échappe `<`, `>`, `&` en
`<`, `>`, `&` dans le markdown OCR du sidecar.
Correctif : `json.Encoder` avec `SetEscapeHTML(false)`.

### F6. Résultat OCR vide écrit comme `.md` d'1 octet, figé comme traité
`internal/clean/clean.go` (`normalize`, ~l.43) et le chemin d'écriture. `normalize("")` renvoie
`"\n"` ; un markdown OCR vide écrit un `.md` d'1 octet. Au scan suivant, `NeedsProcessing` teste
`Size()==0` (faux pour 1 octet) et saute le PDF à jamais. Une conversion dégénérée est figée comme
réussie.
Correctif : traiter un résultat OCR vide (markdown vide après nettoyage) comme un échec du document
(compté `failed`, `.ocr.err.txt`), ne pas écrire de `.md` dégénéré.

### F7. `--pages` 0-based vs libellé 1-based
`cmd/pdf2md/main.go` (libellé `--pages`) et `internal/ocr/mistral.go`. Le format chaîne est valide
(l'API accepte « 0,1,2 » ou « 0-5 »), mais l'API est 0-based (« Page numbers start from 0 ») alors
que le libellé donne des exemples 1-based (`1-10`). `--pages 1-10` traite en fait les 2e à 11e pages.
Correctif : documenter le 0-based dans le libellé (ou convertir 1-based vers 0-based en interne, en
le documentant).

### F8. `nbPages` renvoie 1 pour une sortie vide
`internal/ocr/local.go` (`nbPages`, ~l.63). `strings.Count(out,"\f")+1` renvoie 1 même pour une
sortie vide ; le sidecar indique `page_count:1` à côté d'un `.md` vide.
Correctif : renvoyer 0 quand la sortie est vide.

## Nettoyage (priorité basse)

### F9. `sha256File` relit le PDF
`internal/sidecar/sidecar.go` (~l.36). Les octets du PDF ont déjà été lus pour le data-URI base64
(sync) ou le JSONL (batch) ; le hash relit le fichier entier (I/O superflue par gros document).
Correctif : passer les octets ou le hash déjà calculés à `sidecar.JSON`.

### F10. Enregistrement des flags communs dupliqué
`cmd/pdf2md/main.go` (`parseFileFlags` / `parseScanFlags`). Neuf `flag.*Var` communs copiés à
l'identique dans les deux fonctions.
Correctif : un `registerCommonFlags(fs *flag.FlagSet, opt *options)`.

### F11. Défauts dupliqués entre paquets
Modèle par défaut `mistral-ocr-latest` et `table_format` `markdown` définis à la fois dans
`internal/ocr/mistral.go` (`ocrRequestBody`) et `cmd/pdf2md/main.go` (flags / `ocrOptions`).
Correctif : une constante exportée partagée, ou un seul point de défaut.

### F12. `stripExt` triplé
`internal/discovery/walk.go` : `MarkdownPath`/`SidecarPath`/`ErrorPath` répètent
`strings.TrimSuffix(p, filepath.Ext(p))`. Correctif : un helper `stripExt` privé.

## Note

F1, F2 et F6 sont les plus prioritaires (perte de données / de résultats / de diagnostic). F3 et F4
ont un impact coût/confidentialité et fiabilité simple à corriger. Le reste est de la robustesse de
bord et du nettoyage.
