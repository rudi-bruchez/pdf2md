# Spécification technique — utilitaire Go de conversion récursive PDF → Markdown via Mistral OCR Batch

## Objectif

Concevoir un utilitaire en Go, orienté ligne de commande, capable de parcourir récursivement un répertoire, de détecter tous les fichiers PDF, de soumettre ceux qui ne sont pas encore traités à l’OCR de Mistral en mode batch, puis de générer pour chaque PDF un fichier Markdown placé à côté du document source avec le même nom de base et l’extension `.md`.[cite:40][cite:42]

L’outil doit privilégier la **qualité du Markdown produit** plutôt que le simple débit, tout en restant idempotent, relançable, observable et sûr face aux interruptions, aux erreurs réseau et aux traitements partiels.[cite:40][cite:41][cite:12]

## Portée fonctionnelle

Le périmètre cible est le suivant :

- Entrée : un répertoire racine local.
- Découverte : parcours récursif des fichiers `*.pdf`.
- Filtrage : exclusion configurable de certains chemins, sous-répertoires ou fichiers déjà traités.
- Traitement OCR : utilisation de l’API Mistral OCR en mode batch avec `endpoint="/v1/ocr"` et un fichier JSONL contenant une requête par document.[cite:40][cite:42][cite:49]
- Sortie principale : un fichier Markdown `nom_du_fichier.md` à côté de `nom_du_fichier.pdf`.
- Sorties secondaires : manifest local, checkpoints, logs structurés, éventuellement un fichier d’erreurs par document.
- Reprise : capacité à relancer l’outil sans retraiter les documents déjà convertis avec succès.

Hors périmètre pour la V1 :

- Interface graphique.
- Traitement distribué multi-machines.
- Réécriture sémantique profonde du contenu extrait.
- OCR de formats autres que PDF.

## Contraintes externes

Le mode batch Mistral repose sur la génération d’un fichier JSONL dans lequel chaque ligne représente une requête avec un `custom_id` unique et un `body` contenant les paramètres de l’appel OCR.[cite:42][cite:44]

L’API OCR fournit, pour chaque page, un champ `markdown`; les tableaux peuvent être demandés au format Markdown via `table_format="markdown"`, et les images peuvent être incluses en base64 avec `include_image_base64=True` si l’on souhaite enrichir ou reconstruire certaines sections du document.[cite:41][cite:12][cite:50]

Le cookbook batch de Mistral recommande explicitement ce mode pour traiter des lots de documents et indique qu’il permet une réduction de coût d’environ 50 % par rapport au mode synchrone standard.[cite:40]

## Objectifs non fonctionnels

### Qualité documentaire

Le fichier Markdown généré doit viser une restitution structurelle maximale à partir de la sortie OCR native :

- conservation des titres et sous-titres détectés ;
- conservation des listes ;
- conservation des tableaux en Markdown lorsqu’ils sont correctement reconstruits par l’API ;
- insertion contrôlée des séparateurs de pages ;
- normalisation des blancs, sauts de ligne, espaces insécables et fins de ligne.

Le principe directeur est de **préserver** la structure OCR issue de Mistral plutôt que de surcorriger agressivement le texte, car le champ `pages[].markdown` constitue déjà la représentation structurée la plus fidèle fournie par l’API.[cite:12][cite:41]

### Idempotence

Un document déjà traité avec succès et inchangé ne doit pas être retraité lors d’une exécution ultérieure. Cette propriété doit rester vraie même après interruption brutale du processus.

### Robustesse

L’outil doit tolérer :

- coupure réseau temporaire ;
- arrêt utilisateur ;
- expiration ou échec d’un job batch ;
- erreurs partielles dans certains documents ;
- présence de fichiers PDF corrompus ou inaccessibles.

### Observabilité

L’exécutable doit produire des logs structurés JSON ou texte structuré, des compteurs d’état, et un résumé final indiquant le nombre de PDFs découverts, ignorés, déjà traités, soumis, réussis et échoués.

## Expérience CLI

### Commande principale

Nom de travail proposé : `pdf2md`.

Exemple :

```bash
pdf2md scan /data/docs \
  --recursive \
  --batch \
  --state-file .pdf2md-state.json \
  --table-format markdown \
  --workers 4
```

### Sous-commandes

- `scan <path>` : découvre, filtre, soumet et traite les résultats.
- `resume <path>` : reprend un traitement interrompu à partir de l’état local.
- `status <path>` : affiche l’état courant du manifest, des lots et des documents.
- `verify <path>` : vérifie la cohérence entre PDFs, manifests et `.md` générés.
- `clean-state <path>` : supprime ou reconstruit l’état local sans toucher aux `.md`.
- `rebuild-markdown <path>` : reconstruit les `.md` à partir des réponses OCR persistées si disponibles.

### Options CLI

Options minimales recommandées :

- `--recursive` : vrai par défaut.
- `--include-hidden` : inclut fichiers et répertoires cachés.
- `--exclude-glob` : motifs d’exclusion répétés.
- `--follow-symlinks` : désactivé par défaut.
- `--batch` : active explicitement le mode batch, activé par défaut en V1.
- `--max-batch-items` : taille maximale d’un lot logique.
- `--max-batch-bytes` : taille maximale approximative du JSONL avant rotation.
- `--table-format` : `markdown` par défaut.[cite:41]
- `--include-image-base64` : faux par défaut ; coûte plus lourd en sortie et en stockage.[cite:41][cite:50]
- `--force` : retraiter même si déjà converti.
- `--force-stale` : retraiter seulement les documents dont l’empreinte source a changé.
- `--dry-run` : découverte et planification sans soumission.
- `--write-sidecar-json` : persiste la réponse OCR normalisée dans un fichier `.ocr.json`.
- `--poll-interval` : fréquence d’interrogation des jobs batch.
- `--api-key-env` : nom de la variable d’environnement contenant la clé API.
- `--log-format` : `text|json`.
- `--state-file` : chemin du manifest local.
- `--fail-fast` : arrêter au premier échec critique.

## Détection des fichiers à traiter

### Règles de découverte

Le programme doit parcourir récursivement l’arborescence de départ et sélectionner les chemins dont l’extension est `.pdf`, insensible à la casse.

Les chemins exclus sont déterminés par :

- motifs glob utilisateurs ;
- répertoires techniques (`.git`, `.cache`, etc.) si configurés ;
- liens symboliques, sauf si l’option dédiée est activée.

### Règles “déjà traité”

Un PDF est considéré comme déjà traité si **toutes** les conditions suivantes sont remplies :

1. le fichier Markdown cible `basename.md` existe ;
2. l’état local contient une entrée `success` pour ce PDF ;
3. l’empreinte actuelle du PDF correspond à celle enregistrée au moment du dernier succès ;
4. la configuration de rendu influente n’a pas changé depuis le dernier succès.

L’empreinte source doit contenir au minimum :

- chemin canonique ou identifiant stable ;
- taille en octets ;
- date de modification ;
- hash de contenu, de préférence SHA-256.

Le hash complet garantit la sûreté, mais pour de très gros volumes l’outil peut proposer un mode optimisé basé sur `(size, mtime)` avec hash différé à la demande.

### Détection de stale output

Le Markdown est considéré obsolète si :

- le PDF a changé ;
- le `.md` est manquant ou vide ;
- le `.md` est plus ancien que le dernier succès enregistré et que l’état est incohérent ;
- des paramètres influents ont changé, par exemple `table_format`, la stratégie de normalisation, ou une version interne de post-traitement.

## Stratégie de nommage et cohabitation des fichiers

Pour un PDF `/docs/foo/bar/report.pdf`, l’outil écrit :

- `/docs/foo/bar/report.md` : sortie Markdown principale ;
- optionnellement `/docs/foo/bar/report.ocr.json` : réponse OCR normalisée ;
- optionnellement `/docs/foo/bar/report.ocr.err.txt` : diagnostic d’échec si traitement impossible.

L’écriture du Markdown doit être atomique : écrire d’abord dans un fichier temporaire du même répertoire, puis effectuer un `rename` final.

## Architecture logicielle

Architecture modulaire recommandée :

- `cmd/pdf2md` : parsing CLI et orchestration.
- `internal/config` : chargement config CLI + env.
- `internal/discovery` : scan récursif, filtres, glob, symlinks.
- `internal/fingerprint` : calcul hash, métadonnées fichiers.
- `internal/state` : manifest local, checkpoints, reprise.
- `internal/batchplan` : constitution de lots JSONL.
- `internal/mistral` : client API files, batch et OCR.
- `internal/poller` : suivi de jobs batch et récupération des sorties.
- `internal/normalize` : normalisation de la réponse OCR.
- `internal/render` : fusion des pages et génération du Markdown final.
- `internal/writeback` : écritures atomiques, sidecars.
- `internal/logging` : logs structurés.

## Modèle de données local

### Manifest principal

Le manifest local peut être un fichier JSON unique ou SQLite. Pour la V1, SQLite est préférable dès le départ pour la robustesse concurrente, les reprises et les requêtes d’état.

Tables recommandées :

#### `documents`

- `id` (clé primaire)
- `source_path`
- `source_path_canonical`
- `source_size_bytes`
- `source_mtime_utc`
- `source_sha256`
- `output_md_path`
- `output_json_path`
- `status` (`discovered|queued|submitted|processing|success|error|stale|skipped`)
- `last_error_code`
- `last_error_message`
- `last_success_at`
- `config_fingerprint`
- `batch_custom_id`
- `batch_job_id`

#### `batches`

- `batch_job_id`
- `input_file_id`
- `output_file_id`
- `status`
- `submitted_at`
- `completed_at`
- `request_count`
- `success_count`
- `error_count`
- `metadata_json`

#### `artifacts`

- `document_id`
- `artifact_type` (`md|ocr_json|error_txt`)
- `path`
- `size_bytes`
- `sha256`
- `created_at`

### Config fingerprint

Le `config_fingerprint` doit refléter tous les paramètres qui changent le rendu, par exemple :

- modèle OCR ;
- `table_format` ;
- `include_image_base64` ;
- règles de normalisation de texte ;
- version de rendu interne.

Ainsi, une évolution de l’outil peut marquer certains fichiers comme `stale` sans qu’il soit nécessaire de modifier le PDF source.

## Flux de traitement

### 1. Découverte

- Scanner les PDFs.
- Calculer ou charger leur empreinte.
- Charger l’état existant.
- Classer chaque document : `already_done`, `stale`, `new`, `error_retryable`, `skipped`.

### 2. Planification batch

Les documents à traiter sont regroupés en lots logiques. Chaque entrée JSONL doit posséder un `custom_id` unique permettant de faire le lien retour entre le résultat batch et le document local.[cite:42]

Chaque ligne doit contenir au minimum :

```json
{
  "custom_id": "doc::<stable-id>",
  "body": {
    "model": "mistral-ocr-latest",
    "document": {
      "type": "document_url",
      "document_url": "data:application/pdf;base64,..."
    },
    "table_format": "markdown",
    "include_image_base64": false
  }
}
```

Cette structure correspond au schéma batch documenté par Mistral pour l’endpoint OCR.[cite:40][cite:42][cite:44]

### 3. Upload et création du job

Le fichier JSONL doit être téléversé comme fichier de batch, puis associé à un job batch créé avec l’endpoint `/v1/ocr`.[cite:40][cite:42][cite:49]

Métadonnées recommandées sur le job :

- racine de scan ;
- timestamp ;
- version de l’outil ;
- nombre de documents ;
- config fingerprint.

### 4. Polling

Le client doit interroger périodiquement le statut du job jusqu’à état terminal : succès, erreur, annulation ou expiration.[cite:42][cite:49]

Le poller doit supporter :

- backoff progressif ;
- interruption utilisateur propre ;
- persistance de l’état du job pour reprise ultérieure.

### 5. Récupération des résultats

Une fois terminé, le fichier de sortie du batch doit être téléchargé et parsé. Chaque ligne de résultat doit être rattachée à son `custom_id` d’origine pour reconstituer le mapping document → réponse OCR.[cite:42]

### 6. Génération du Markdown

Le rendu final doit être basé sur la concaténation ordonnée des `pages[].markdown`, avec post-traitements prudents et déterministes.[cite:12][cite:41]

### 7. Écriture atomique et commit d’état

Le `.md` est écrit de façon atomique, puis l’état passe à `success` seulement après validation finale de l’écriture.

## Spécification de rendu Markdown

### Source de vérité

La source principale de rendu est le champ `pages[].markdown` renvoyé par l’API OCR.[cite:12][cite:41]

### Règles de fusion des pages

Rendu recommandé :

- concaténer les pages dans l’ordre ;
- insérer exactement deux sauts de ligne entre pages ;
- optionnellement ajouter un séparateur HTML commenté `<!-- page: N -->` pour debug, désactivé par défaut ;
- éviter toute réinjection automatique du numéro de page si celui-ci est déjà présent dans le contenu OCR.

### Normalisation minimale

- convertir CRLF en LF ;
- supprimer les espaces de fin de ligne ;
- réduire les séquences de plus de 2 lignes vides à 2 ;
- normaliser les espaces insécables lorsque cela ne casse pas les tableaux ;
- préserver l’intégrité des blocs de code, listes et tableaux Markdown.

### Normalisation avancée facultative

Option activable en V1 ou V2 :

- correction de césures de fin de ligne quand un mot est coupé entre deux lignes hors tableau ;
- fusion prudente des paragraphes cassés artificiellement ;
- déduplication d’en-têtes/pieds de page répétés si leur détection est robuste.

Ces corrections doivent être **conservatrices** pour éviter de détériorer les tableaux, les citations, les références ou les textes académiques.

### Tableaux

Le paramètre `table_format="markdown"` doit être activé par défaut afin de maximiser l’utilisabilité directe du contenu dans un pipeline de notes, RAG ou édition textuelle.[cite:41]

Si un tableau rendu est manifestement invalide au plan syntaxique Markdown, l’outil peut :

- soit le conserver tel quel pour fidélité maximale ;
- soit ajouter une annotation d’avertissement dans le `.ocr.json` ;
- mais ne doit pas “réinventer” librement la structure sans preuve suffisante.

### Images

`include_image_base64` doit rester désactivé par défaut, car il augmente le poids des réponses et n’est utile que si une stratégie spécifique de reconstruction d’illustrations est prévue.[cite:41][cite:50]

## Détection et reprise des traitements déjà effectués

### Politique de skip

Un document est `skipped` si son `.md` existe, son hash source correspond, son dernier statut est `success` et sa config fingerprint correspond.

### Politique de retry

Les erreurs sont classées :

- `retryable` : timeout, erreur HTTP 5xx, batch interrompu, output indisponible temporairement ;
- `non_retryable` : PDF illisible localement, permissions, payload invalide persistant, réponse irrécupérable.

Le retry doit être configurable avec :

- nombre maximal de tentatives ;
- backoff exponentiel ;
- jitter.

### Reprise après crash

Au redémarrage, l’outil doit pouvoir :

- reprendre un job batch déjà soumis mais non finalisé ;
- re-télécharger le résultat si le job est terminé mais non consommé ;
- éviter de recréer un lot déjà en cours si son `batch_job_id` est connu.

## Gestion de la qualité

### Critères de qualité minimum

Chaque document réussi doit satisfaire les invariants suivants :

- fichier `.md` non vide ;
- au moins une page OCR présente ;
- ordre des pages respecté ;
- encodage UTF-8 ;
- absence de rupture d’écriture atomique ;
- cohérence taille/empreinte enregistrée dans le manifest.

### Score qualité interne

L’outil peut calculer un score heuristique optionnel, non bloquant :

- longueur totale du Markdown ;
- ratio alphanumérique ;
- nombre de pages OCR vs pages PDF attendues si disponible ;
- proportion de placeholders image ;
- présence de tableaux non fermés.

Ce score ne doit pas empêcher l’écriture, mais doit aider à repérer les sorties suspectes.

## API Mistral — abstractions requises

Le client Go doit encapsuler trois familles d’opérations :

- upload de fichiers batch ;
- création et suivi des jobs batch ;
- récupération et parsing du fichier de sortie batch.[cite:42][cite:49]

Le payload OCR doit exposer au minimum :

- `model` ;
- `document` avec `type=document_url` et un data URI PDF ;
- `table_format` ;
- `include_image_base64`.[cite:12][cite:41]

## Recommandations d’implémentation Go

### Version et dépendances

- Go 1.23+ recommandé.
- CLI : `cobra` ou `kong`.
- Logs : `slog`.
- Config : stdlib + flags, ou `viper` si besoin réel.
- SQLite : `modernc.org/sqlite` ou `mattn/go-sqlite3` selon contraintes de build.
- Hash : `crypto/sha256`.
- HTTP : `net/http` avec timeouts explicites.

### Concurrence

La découverte et le fingerprinting peuvent être parallélisés via un worker pool borné.

La génération du batch JSONL doit rester déterministe. L’écriture du state store doit être sérialisée ou transactionnelle.

### HTTP

Le client HTTP doit configurer :

- timeout global ;
- retry conditionnel ;
- user-agent incluant version du binaire ;
- limites sur taille de réponse ;
- propagation de contexte pour annulation.

## Sécurité et confidentialité

Le binaire ne doit jamais journaliser :

- la clé API ;
- les contenus base64 des PDFs ;
- des extraits documentaires complets en niveau de log normal.

Les logs doivent se limiter aux métadonnées de traitement : chemin, taille, hash raccourci, états, identifiants batch.

Le stockage optionnel du `.ocr.json` doit être désactivable car il peut contenir des informations sensibles issues des documents.

## Format des logs

Exemples d’événements :

- `scan_started`
- `pdf_discovered`
- `pdf_skipped_already_processed`
- `batch_file_created`
- `batch_job_submitted`
- `batch_job_polled`
- `batch_job_completed`
- `ocr_result_attached`
- `markdown_written`
- `document_failed`
- `run_summary`

Champs communs :

- `ts`
- `level`
- `event`
- `path`
- `document_id`
- `batch_job_id`
- `custom_id`
- `duration_ms`
- `error`

## Cas limites

L’outil doit définir un comportement explicite pour :

- PDF vide ;
- PDF protégé par mot de passe ;
- PDF renommé mais déjà traité ailleurs ;
- collision de nom `foo.pdf` / `foo.md` préexistant manuel ;
- Markdown existant mais manifest absent ;
- manifest existant mais Markdown supprimé ;
- job batch réussi partiellement ;
- résultat batch contenant une erreur pour certains `custom_id`.

## Stratégie d’erreur

### Erreurs documentaires

Une erreur documentaire ne doit pas faire échouer tout le run. Le document passe en `error`, le lot continue.

### Erreurs de lot

Si un lot échoue entièrement, le système doit :

- marquer les documents associés comme `submitted` ou `error_retryable` selon l’état réel ;
- conserver l’identifiant du job et la trace de l’input ;
- permettre une reprise sans redécouverte complète.

### Code de sortie CLI

- `0` : succès complet ou succès avec fichiers ignorés.
- `1` : erreur fatale globale.
- `2` : succès partiel avec au moins un document en erreur.

## Tests

### Tests unitaires

- normalisation Markdown ;
- fingerprinting ;
- détection stale ;
- mapping `custom_id` ↔ document ;
- parsing des résultats batch ;
- règles de skip et retry.

### Tests d’intégration

- scan d’un arbre réel temporaire ;
- batch JSONL généré correctement ;
- reprise après interruption ;
- écriture atomique des `.md` ;
- cohérence SQLite ↔ fichiers de sortie.

### Tests end-to-end

- petit corpus de PDFs de référence ;
- exécution complète en sandbox contrôlé ;
- relance sans changement : aucun retraitement ;
- modification d’un seul PDF : retraitement ciblé seulement.

## Critères d’acceptation V1

La V1 est acceptable si les propriétés suivantes sont vérifiées :

1. tous les PDFs d’un répertoire récursif sont détectés ;
2. seuls les PDFs non encore traités ou devenus obsolètes sont soumis ;
3. les requêtes OCR sont envoyées en batch via JSONL et `endpoint="/v1/ocr"` ;[cite:40][cite:42]
4. chaque résultat est rapproché de son document source via `custom_id` ;[cite:42]
5. un fichier `.md` UTF-8 non vide est écrit à côté de chaque PDF réussi ;
6. une seconde exécution sans changement n’envoie aucun PDF déjà traité ;
7. une interruption puis reprise ne corrompt ni le manifest ni les `.md` ;
8. les tableaux sont demandés en Markdown ;[cite:41]
9. le résumé final distingue clairement succès, skip, stale et erreurs ;
10. le système supporte le traitement partiel sans bloquer tout le lot.

## Roadmap post-V1

- déduplication inter-répertoires par hash de contenu ;
- cache de réponses OCR partagé ;
- extraction des métadonnées PDF (titre, auteur, pages) ;
- génération d’un index global Markdown/CSV/SQLite ;
- mode watch sur répertoire ;
- support DOCX/PPTX/images ;
- heuristiques avancées de suppression d’en-têtes et pieds de page ;
- enrichissement optionnel via second passage LLM local pour nettoyage éditorial.

## Décisions proposées

### Décision 1 — stockage d’état

Choix recommandé : SQLite plutôt que JSON. SQLite simplifie les reprises, les mises à jour transactionnelles, les requêtes d’état et la robustesse sous concurrence légère.

### Décision 2 — format de sortie principal

Choix recommandé : Markdown brut à côté du PDF, sans sous-répertoire dédié, pour coller exactement au besoin d’usage local.

### Décision 3 — qualité maximale par défaut

Choix recommandé : `table_format=markdown`, `include_image_base64=false`, normalisation conservative, sidecar `.ocr.json` optionnel seulement.[cite:41][cite:50]

### Décision 4 — stratégie “déjà traité”

Choix recommandé : hash SHA-256 + config fingerprint + présence du `.md` + statut `success`.

### Décision 5 — granularité batch

Choix recommandé : batch logique borné par nombre de documents et taille approximative d’entrée, afin d’éviter un unique lot monolithique trop difficile à reprendre.

## Pseudo-flux de référence

```text
scan(root)
  -> discover PDFs
  -> fingerprint PDFs
  -> load state
  -> classify docs
  -> build JSONL batch(es)
  -> upload batch file(s)
  -> create batch job(s) on /v1/ocr
  -> poll until terminal state
  -> download output file(s)
  -> map result lines by custom_id
  -> merge pages[].markdown
  -> normalize conservatively
  -> write .md atomically next to source PDF
  -> update state store
  -> print summary and exit code
```

## Prompt de développement pour Claude Code

Prompt de départ recommandé pour implémentation :

```text
Build a Go CLI named pdf2md.

Requirements:
- Recursively scan a root directory for PDF files.
- For each PDF, create a Markdown file next to it with the same basename.
- Skip already processed PDFs unless the source file changed or --force is used.
- Use SQLite as the local state store.
- Use Mistral OCR in batch mode only.
- Build JSONL batch requests with one request per PDF, using a stable custom_id.
- Submit batches to the Mistral Batch API endpoint /v1/ocr.
- Poll batch jobs until completion, download output, map results back via custom_id.
- Generate final Markdown from response.pages[].markdown.
- Use table_format=markdown by default.
- Keep post-processing conservative and deterministic.
- Write output atomically.
- Implement commands: scan, resume, status, verify.
- Add structured logging with slog.
- Add unit tests for fingerprinting, stale detection, OCR result mapping, and markdown normalization.
- Add integration tests for resume and skip behavior.
```

## Résultat attendu

Le livrable final attendu est un binaire Go autonome qui transforme un corpus local de PDF en fichiers Markdown de haute qualité, relançable sans retraitement inutile, piloté en batch via Mistral OCR, avec un état local robuste et un comportement déterministe de bout en bout.[cite:40][cite:42][cite:12]
