# pdf2md P2 : parallélisation des lots batch

Date : 2026-06-28
Statut : design validé en brainstorm, prêt pour le plan d'implémentation.

Remplacer la boucle séquentielle de soumission des lots de `runScan` par un pool de workers borné
qui soumet, poll et écrit plusieurs lots concurremment, pour recouvrir les latences de file du Batch
API Mistral. Le journal `inflight.json` passe d'un job à la fois à plusieurs jobs en vol. Cette
itération intègre aussi quatre findings de la revue xhigh qui touchent l'orchestration batch
(double comptage, garde `OutputFileID`, journal écrasé par `--force`, erreur de chargement du
journal). Les autres findings sont dans `2026-06-28-revue-findings-backlog.md`.

## 1. Motivation

Le bundling P1 a ramené le cas courant (corpus tenant en un lot) à une seule latence de file. Quand
le byte-capping force plusieurs lots (gros corpus, beaucoup de gros livres), `runScan` les traite en
série : le mur-temps est la somme des latences de file. La parallélisation recouvre ces latences.

## 2. Portée

Dans le périmètre :

- pool de workers borné traitant K lots concurremment (soumission, polling, écriture) ;
- journal multi-jobs concurrent-safe ;
- sémantique d'échec tolérante (un lot échoué n'annule pas les autres) ;
- préservation du journal à l'interruption pour la reprise ;
- intégration des findings d'orchestration : double comptage à la reprise implicite, garde
  `OutputFileID` vide, drainage du journal indépendant de `--force`, gestion de l'erreur de
  `batch.Load`.
- extraction de l'orchestration scan dans un fichier dédié.

Hors périmètre : paralléliser `runResume` (reste séquentiel) ; l'upload Files API pour gros
documents ; les findings non liés à l'orchestration (troncature 64 Mo, message d'erreur par
document, `--exclude-glob`, SIGTERM, sidecar HTML, `.md` vide, etc., voir le backlog).

Le mode fichier unique et le backend local ne sont pas concernés.

## 3. Modèle de concurrence

Pool borné par `K` (`--batch-concurrency`, défaut 4 ; `K <= 1` redonne le comportement séquentiel).
Implémentation stdlib : un sémaphore (canal tamponné de capacité K) plus un `sync.WaitGroup` ; un
`sync.Mutex` protège l'état partagé (compteurs du résumé, ensemble des jobs en vol, première erreur
d'interruption).

Pour chaque lot, une goroutine exécute `SubmitBatch → poll → écrire`. Les écritures de `.md` sont
indépendantes, leur ordre n'importe pas. Le découpage des lots (`ChunkBySize`) reste déterministe ;
les totaux, agrégés sous mutex, restent déterministes quelle que soit l'entrelacement.

La concurrence vit dans une fonction dédiée `processChunks(ctx, b, root, chunks, opt, sopt, poll)
(summary, error)` ; `runScan` la délègue.

## 4. Journal multi-jobs (concurrent-safe)

`Journal.Jobs` est déjà un slice ; on l'utilise désormais pour plusieurs jobs en vol simultanés.
L'orchestrateur tient en mémoire l'ensemble des handles en vol, sous mutex :

- à la soumission réussie d'un lot : ajouter le handle, écrire le journal (`batch.Save` atomique) ;
- à l'état terminal d'un lot (succès ou échec) : retirer le handle, réécrire le journal ;
- quand l'ensemble est vide en fin de run (et qu'il n'y a pas eu d'interruption) : supprimer le
  fichier.

Le journal n'est donc jamais écrasé par un seul job : il reflète l'union des jobs réellement en vol.
Aucune nouvelle API `internal/batch` n'est requise (`Save`/`Load`/`Remove` existent) ; l'orchestrateur
passe un instantané `Journal{Jobs: …}` à `Save` sous mutex.

## 5. Sémantique d'échec (tolérante)

Un lot dont le job batch termine en `FAILED`/expiré, ou dont le poll renvoie une erreur hors
interruption, ne fait pas tomber le run :

- ses documents sont comptés `failed` et un `.ocr.err.txt` est écrit pour chacun (helper `failChunk`
  qui itère les chemins du lot) ;
- son handle est retiré du journal (les `.md` manquants seront re-planifiés au prochain scan) ;
- les autres lots continuent.

Le run retourne sans erreur fatale ; `dispatch` mappe `summary.failed > 0` au code de sortie 2.

### Garde `OutputFileID` vide (finding #5)

Avant `FetchResults`, si l'`OutputFileID` (issu du poll, ou du handle de journal pour la reprise)
est vide, le lot est traité comme un échec via `failChunk`, sans construire la requête
`/v1/files//content`. Vaut pour `processChunks` et `runResume`.

## 6. Interruption (Ctrl-C / SIGINT)

Si le `context` est annulé pendant `SubmitBatch` ou le poll, la goroutine s'arrête sans compter
`failed` et laisse son handle dans le journal (s'il a été soumis). En fin de run, si une
interruption a été détectée, le journal est conservé (jobs en vol) et le run retourne l'erreur de
contexte (code 1). Seul ce cas conserve le journal ; tout échec réel retire le job concerné.
`resume` reprendra ces jobs.

(Note : la prise en compte de SIGTERM en plus de SIGINT est un finding distinct, F4 du backlog, non
traité ici.)

## 7. Reprise (`runResume`)

`runResume` devient tolérant et cohérent : pour chaque job du journal, il poll ; succès, il écrit
(avec la garde `OutputFileID`) et retire le job ; échec terminal, il compte `failed` + `.ocr.err.txt`
et retire le job ; interruption, il préserve. Il reste séquentiel (chemin de récupération, rare) ;
reprendre plusieurs jobs paie leurs latences en série, acceptable pour un cas de crash.

## 8. Drainage du journal au scan (findings #2, #9, #12)

Au démarrage de `runScan`, après la découverte et le court-circuit `dry-run`, on draine le journal
en vol AVANT la classification, quel que soit `--force` :

- chargement via `batch.Load`. Si `Load` renvoie une erreur (journal corrompu), on journalise un
  avertissement, on supprime le fichier corrompu (auto-réparation) et on continue le scan sans
  reprise. Plus de batch en attente ignoré à jamais (finding #12).
- si un journal existe, on appelle `runResume` pour consommer les jobs en vol (écrire les `.md` des
  succès). Ce drainage a lieu même avec `--force`, pour ne pas abandonner un batch déjà payé
  (finding #9).
- les compteurs de cette reprise implicite NE sont PAS reversés dans le résumé du scan : la
  classification qui suit compte les fichiers récupérés comme `skipped` (déjà faits) et remet les
  échecs récupérés dans `todo` (re-soumis dans le même run). Chaque PDF est donc compté une seule
  fois, `discovered = skipped + soumis`. Le double comptage `succeeded + skipped` disparaît
  (finding #2).

Edge accepté et noté : avec `--force`, un fichier récupéré par le drainage puis re-traité par la
classification est repayé une fois. Cas rare ; le compromis évite l'abandon d'un job en vol.

## 9. Flags

`--batch-concurrency <n>` ajouté au mode scan, porté dans `scanOptions` (champ `concurrency int`).
`n <= 0` est ramené à 1 (séquentiel). Défaut 4.

## 10. Architecture (fichiers)

`cmd/pdf2md/main.go` a grossi ; on extrait l'orchestration scan dans `cmd/pdf2md/scan.go` (déplacement
de `runScan`, `runResume`, `writeResults`, `pollUntilDone`, `scanOptions`, `summary`, `pollFunc`,
plus les nouveaux `processChunks` et `failChunk`). `main.go` garde `dispatch`, le parsing des flags,
`runFile`, `buildBackend`, `selectBackend`, `ocrOptions`, le logger. Même paquet `main`, donc les
tests existants (`main_test.go`) accèdent toujours à tout. Pas de refonte de logique au-delà du
découpage et de la parallélisation.

## 11. Tests

- `processChunks` via backend factice + `immediatePoll` : N lots écrivent tous leurs `.md`,
  compteurs corrects, journal supprimé à la fin ; un lot dont le fake renvoie l'état `FAILED` compte
  `failed`, écrit `.ocr.err.txt`, et n'empêche pas les autres (run sans erreur, `failed > 0`) ;
  concurrence bornée (un fake instrumenté qui compte les appels simultanés ne dépasse jamais K).
- Garde `OutputFileID` vide : un fake renvoyant `SUCCESS` sans `OutputFileID` compte le lot `failed`
  sans appeler `FetchResults`.
- Journal multi-jobs : après soumission de plusieurs lots, le journal contient plusieurs handles ;
  `resume` les consomme tous.
- Drainage indépendant de `--force` : un journal en vol pré-existant est consommé même avec
  `--force` (pas d'abandon).
- Pas de double comptage : un scan avec journal en vol pré-existant donne `discovered = skipped +
  soumis`, sans recompter le fichier récupéré.
- Journal corrompu : un `inflight.json` illisible est supprimé et le scan continue (avertissement).
- Reprise tolérante : un job réussi et un job `FAILED` dans le journal donnent un succès et un
  échec, journal supprimé.

## 12. Critères d'acceptation

1. Un corpus découpé en plusieurs lots les traite concurremment (au plus K en vol) ; tous les `.md`
   sont écrits ; compteurs corrects.
2. Un lot en échec n'affecte que ses documents (`failed` + `.ocr.err.txt`) ; les autres aboutissent ;
   code 2.
3. Une interruption préserve le journal des jobs en vol ; `resume` les termine sans repayer les
   `.md` déjà écrits.
4. `--batch-concurrency` borne le nombre de lots en vol ; `1` reproduit le comportement séquentiel.
5. Le découpage et les totaux restent déterministes.
6. `scan --force` avec un job en vol draine d'abord le journal (pas d'abandon de batch payé).
7. Un PDF récupéré par la reprise implicite est compté une seule fois (`discovered = skipped +
   soumis`).
8. Un job `SUCCESS` sans `OutputFileID` compte ses documents `failed` sans requête malformée.
9. Un `inflight.json` corrompu est signalé, supprimé, et n'empêche pas le scan.
