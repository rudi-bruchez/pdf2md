# pdf2md P1 : bundling robuste des lots batch (découpage par taille)

Date : 2026-06-27
Statut : design validé en brainstorm, prêt pour le plan d'implémentation.

Rendre le regroupement par défaut des documents en un lot batch robuste face aux gros corpus, en
câblant `--max-batch-bytes` pour découper automatiquement le JSONL d'entrée par taille. Affine la
note `2026-06-27-pdf2md-p1-batch-parallelisation.md` selon l'arbitrage retenu : bundling d'abord,
parallélisme reporté en P2.

## 1. Contexte et motivation

Premier run réel sur 21 PDF : 20 soumis, 20 réussis, mais environ 2 h 26 min parce que le run avait
été lancé avec `--max-batch-items 1`, créant 20 jobs batch en série. Le défaut P0
(`--max-batch-items 0`) met au contraire tous les documents dans un seul lot, ce qui paie une seule
latence de file. Le défaut bundle donc déjà.

Le risque du défaut n'est pas la lenteur mais la taille : un lot unique contenant plusieurs livres
de 19 à 25 Mo encodés en base64 produirait un JSONL de l'ordre de 250 Mo, susceptible de dépasser
la limite de taille du fichier d'entrée du Batch API Mistral. Le P0 ne borne pas cette taille
(`--max-batch-bytes` est parsé mais non appliqué). P1 corrige exactement ce point.

## 2. Portée

Dans le périmètre :

- câbler `--max-batch-bytes` : le découpage des documents en lots est borné par une taille
  approximative de JSONL, en plus de la borne de nombre `--max-batch-items` ;
- estimer la taille de chaque document sans le lire ;
- un défaut de `--max-batch-bytes` conservateur et configurable.

Hors périmètre (reste P2, séparé) :

- parallélisation des lots (soumettre et poller plusieurs jobs concurrents) ;
- bascule vers la Files API (référence par `file_id`) pour les documents trop gros plutôt que
  l'inline base64.

Inchangé : `runScan` garde sa boucle séquentielle par lot ; le journal `inflight.json` et la
reprise restent tels quels (un seul batch en vol à la fois).

## 3. Estimation de taille

La taille de la ligne JSONL d'un document est dominée par le document encodé en base64. On l'estime
sans lire le fichier, à partir de `os.Stat` :

```
tailleBase64 ≈ 4 * ceil(tailleFichier / 3)
tailleLigne  ≈ tailleBase64 + surcoûtFixe
```

`surcoûtFixe` couvre l'enveloppe JSON déterministe d'une ligne (`custom_id`, clés du `body`, préfixe
`data:application/pdf;base64,`, modèle, `table_format`, etc.). Une constante de quelques centaines
d'octets suffit ; l'estimation n'a pas besoin d'être exacte, seulement conservatrice (surestimer
plutôt que sous-estimer, pour ne pas viser au-dessus de la limite réelle).

## 4. Découpage byte-aware

Un découpeur glouton remplace le `Chunk(jobs, maxItems)` du P0 par un découpage borné par deux
critères :

```
pour chaque job (dans l'ordre trié, déterministe) :
  ligne = tailleLigne(job)
  si lot courant non vide ET (octetsCourants + ligne > maxBytes
                              OU nombreCourant + 1 > maxItems quand maxItems > 0) :
    clore le lot courant, en ouvrir un nouveau
  ajouter le job au lot courant ; octetsCourants += ligne ; nombreCourant++
clore le dernier lot
```

Règles :

- `maxBytes <= 0` désactive la borne de taille (comportement P0 : un seul lot, sous réserve de
  `maxItems`).
- `maxItems <= 0` désactive la borne de nombre.
- Document seul trop gros (`tailleLigne(job) > maxBytes`) : il forme à lui seul un lot d'un
  document. On ne peut pas scinder un document ; on l'envoie seul en inline. S'il dépasse aussi la
  limite par document de Mistral, il échoue proprement (`failed++`, code de sortie 2) sans affecter
  les autres lots.
- Déterminisme : l'ordre des jobs est trié en amont (inchangé depuis le P0) ; à entrée identique, le
  découpage est identique.

## 5. Flags et défauts

- `--max-batch-bytes <n>` : taille maximale approximative du JSONL d'un lot. Défaut conservateur,
  de l'ordre de 100 Mo, à épingler sur la limite réelle du fichier d'entrée batch de Mistral au
  moment d'implémenter (la doc récupérée dans `specs/mistral/` ne l'expose pas en clair ; vérifier
  sur la doc à jour). Le défaut doit rester nettement sous la limite documentée.
- `--max-batch-items <n>` : conservé, défaut `0` (pas de borne de nombre). Les deux bornes
  s'appliquent ; la première atteinte ferme le lot. Si Mistral documente un nombre maximal de
  requêtes par batch, en faire un défaut de `maxItems` à l'implémentation.

## 6. Orchestration

`runScan` appelle le nouveau découpeur byte-aware au lieu de `Chunk(jobs, maxItems)`, puis itère sur
les lots comme aujourd'hui : `SubmitBatch`, écrire le journal, poller, écrire les `.md`, supprimer
le journal, lot suivant. Aucune autre modification. Conséquence : un corpus qui tient sous le budget
passe en un seul lot ; un corpus plus gros passe en plusieurs lots séquentiels bornés, au lieu d'un
lot unique surdimensionné qui serait rejeté.

## 7. Architecture (fichiers touchés)

- `internal/batch/plan.go` : remplacer/compléter `Chunk` par un découpeur byte-aware. Ajouter
  l'estimation de taille par document (`os.Stat` + formule base64). Le calcul de `custom_id` et
  `PlanJobs` sont inchangés.
- `cmd/pdf2md/main.go` : ajouter `maxBytes` à `scanOptions` (déjà prévu par le P0 mais non câblé),
  passer la borne au découpeur, registrer le défaut sur `--max-batch-bytes`.
- Aucun changement à `internal/ocr`, au journal, ni à la reprise.

## 8. Tests

Unitaires (`internal/batch`) :

- estimation de taille : une taille de fichier connue donne la taille base64 attendue (à la
  constante de surcoût près) ;
- découpeur : un ensemble dont la somme tient sous le budget donne un seul lot ; un ensemble qui
  dépasse donne le nombre minimal de lots bornés, aucun au-dessus de `maxBytes` ; un document seul
  surdimensionné forme son propre lot ; la borne `maxItems` interagit correctement (la première
  atteinte ferme) ; `maxBytes <= 0` et `maxItems <= 0` désactivent leur borne respective ; ordre
  déterministe.

Les tailles sont fournies par de petits fichiers temporaires de taille connue (ou une fonction
d'estimation prenant la taille en paramètre, injectable pour le test).

Intégration (`cmd/pdf2md`) :

- un arbre temporaire dont la taille estimée force deux lots produit deux appels `SubmitBatch` (via
  le backend factice enregistreur déjà utilisé pour la non-régression de reprise) et écrit tous les
  `.md`.

## 9. Critères d'acceptation

1. Un corpus dont le JSONL estimé tient sous `--max-batch-bytes` est soumis en un seul lot.
2. Un corpus au-dessus du budget est scindé automatiquement en lots bornés, sans
   `--max-batch-items` manuel, aucun lot ne dépassant `--max-batch-bytes`.
3. Un document dont la ligne estimée dépasse le budget est envoyé seul dans son propre lot, et
   réussit ou échoue proprement sans casser les autres lots.
4. Le comportement reste déterministe : même corpus, même découpage.
5. Le journal et la reprise fonctionnent à l'identique du P0 sur chaque lot.

## 10. Suite

P2 dépendant, à brainstormer séparément le moment venu : parallélisation des lots (pool borné de
jobs concurrents, journal et reprise multi-jobs) et upload via la Files API pour les documents trop
gros. Cette spec laisse l'orchestration séquentielle en place précisément pour que la
parallélisation soit un ajout localisé ensuite.
