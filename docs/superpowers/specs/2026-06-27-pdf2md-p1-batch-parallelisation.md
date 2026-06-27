# pdf2md P1 : parallélisation et bundling des lots batch

Date : 2026-06-27
Statut : note P1, motivée par un run réel. À brainstormer puis planifier avant implémentation.

## Constat (run réel)

Premier scan réel sur un corpus de 21 PDF (répertoire `the-expertise-illusion/sources`, livres de
2 à 25 Mo). 20 documents soumis, 20 réussis, 0 échec. Durée totale : environ 2 h 26 min.

Ce temps ne vient pas de l'OCR : un article de 2 Mo s'océrise en quelques secondes, un cycle batch
complet sur un fichier d'une page a pris ~32 s. Il vient du fait que le run a été lancé avec
`--max-batch-items 1` (choix de prudence pour isoler un éventuel échec d'un gros livre), ce qui a
créé 20 jobs batch traités en série. Chaque job paie la latence de file d'attente du Batch API
Mistral, et `runScan` attend la fin d'un job avant de soumettre le suivant. Coût dominant : la
somme des latences de file, pas l'OCR.

## Problème

`runScan` (P0) traite les lots séquentiellement : pour chaque chunk, il fait `SubmitBatch`, puis
poll jusqu'à l'état terminal, puis écrit les `.md`, puis passe au chunk suivant. Conséquence :

- avec `--max-batch-items 1`, N documents donnent N jobs en série ; le mur-temps est la somme des
  latences de file ;
- même avec des lots plus gros, les lots successifs ne se recouvrent pas.

## Objectif

Que le mur-temps d'un corpus se rapproche de la latence du lot le plus lent plus un surcoût borné,
au lieu de la somme des lots. Deux leviers complémentaires.

### Levier 1 : bundling (regrouper plus de documents par lot)

Un job batch peut contenir beaucoup de documents (une ligne JSONL par document). Mettre N documents
dans un seul lot amortit une seule latence de file sur N documents.

- Relever le défaut de `--max-batch-items` (P0 : illimité, donc un seul lot ; mais le run a forcé 1).
  Choisir un défaut raisonnable, par exemple quelques dizaines à une centaine de documents par lot.
- Câbler enfin `--max-batch-bytes` (parsé mais non appliqué en P0) pour borner la taille du JSONL :
  c'est nécessaire dès qu'on bundle des gros livres en base64 inline, sous peine de dépasser la
  limite de taille du fichier d'entrée batch. Le découpage devient : borné par nombre de documents
  ET par taille approximative.

### Levier 2 : parallélisme (soumettre et suivre plusieurs lots à la fois)

Soumettre plusieurs jobs batch et les poller ensemble, pour recouvrir les latences de file.

- Un pool de workers borné (réutiliser l'esprit du worker pool de discovery) qui soumet jusqu'à K
  lots concurrents et les poll en parallèle.
- Le journal `inflight.json` porte déjà un tableau `Jobs` : il peut référencer plusieurs jobs en
  vol simultanément. La reprise (`resume`) doit consommer tous les jobs du journal, pas un seul.
- Le poller doit suivre K jobs sans bloquer ; écriture des `.md` au fil des jobs qui terminent.

Les deux leviers se composent : bundler en lots de taille bornée, puis soumettre plusieurs de ces
lots en parallèle.

## Points de conception à trancher (au brainstorm)

- Borne de concurrence K (défaut, flag `--batch-concurrency` ?).
- Interaction bundling/inline : un lot de plusieurs gros livres en base64 peut dépasser la limite
  d'entrée ; `--max-batch-bytes` doit primer sur `--max-batch-items` au découpage.
- Gros fichiers : décider si, au-delà d'un seuil de taille, on bascule sur l'upload via la Files API
  (référence par `file_id`) plutôt que l'inline base64. Le run réel a montré que l'inline passe
  jusqu'à 25 Mo, donc ce n'est pas bloquant, mais l'upload réduirait la taille des JSONL et donc le
  besoin de chunker par octets. À évaluer comme option distincte.
- Échecs partiels avec parallélisme : un job en échec ne doit pas annuler les autres ; les codes de
  sortie (0/2) et le résumé doivent agréger correctement sur K jobs.
- Déterminisme : la construction de chaque JSONL reste déterministe ; l'ordre d'écriture des `.md`
  n'a pas d'importance puisque chaque `.md` est indépendant.
- Reprise : `resume` doit poller et consommer plusieurs jobs en vol, et ne supprimer le journal
  qu'une fois tous les jobs consommés (ou retirer du journal les jobs consommés un par un).

## Critères d'acceptation

- Un corpus de N documents homogènes termine en un mur-temps proche de la latence d'un seul lot,
  pas de la somme.
- `--max-batch-bytes` est respecté : aucun JSONL d'entrée ne dépasse la borne, gros livres compris.
- Une interruption pendant plusieurs lots en vol est reprise par `resume` sans repayer ni perdre de
  documents, le journal reflétant tous les jobs en vol.
- Les échecs partiels n'affectent que les documents concernés ; résumé et code de sortie corrects.

## Hors périmètre de cette note

Reste P1/P2 indépendant : backend local liteparse, `--pages`, sidecars `.ocr.json`, logs JSON,
conversion Markdown vers AsciiDoc (spec dédiée), autres clients OCR.
