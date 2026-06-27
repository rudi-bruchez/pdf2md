> From: https://www.perplexity.ai/search/68d1d67f-17fa-4409-8ceb-007e969e1622

# you asked

https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr

comment l'utiliser avec Claude code pour transformer des PDF en Markdown ?

---

# perplexity response

Oui : le plus simple avec Claude Code est de faire de Mistral OCR un **outil externe** dans ton workflow, puis de laisser Claude Code orchestrer soit un script Python, soit une commande CLI qui convertit chaque PDF en `.md`. Le point clé est que l’API OCR de Mistral renvoie déjà du Markdown par page via `response.pages[i].markdown`, et le cookbook batch montre comment soumettre un fichier JSONL à `/v1/ocr` pour traiter beaucoup de documents à coût réduit.[[0]](https://github.com/franckalbinet/mistocr)[[1]](https://mcpmarket.com/tools/skills/pdf-text-extraction-for-llms)

## Principe

Pour un PDF, tu peux appeler directement `client.ocr.process(...)` avec `model="mistral-ocr-latest"` et un document de type `document_url`, puis concaténer les `pages[].markdown` dans un seul fichier Markdown.[[2]](https://docs.mistral.ai/api/endpoint/ocr)[[0]](https://github.com/franckalbinet/mistocr)
Pour beaucoup de PDFs, le cookbook recommande le Batch API : on prépare un JSONL, on l’upload, on crée un job `client.batch.jobs.create(..., endpoint="/v1/ocr")`, puis on récupère le fichier de sortie une fois le job terminé. Le cookbook précise aussi que le batch réduit le coût d’environ 50 % par rapport aux appels unitaires.[[1]](https://mcpmarket.com/tools/skills/pdf-text-extraction-for-llms)

## Avec Claude Code

Le plus naturel dans Claude Code est de lui demander de générer un petit script, par exemple `pdf2md.py`, que tu exécutes dans ton repo local. Claude Code n’a pas besoin d’un connecteur spécial pour ça : il suffit qu’il voie tes PDFs, qu’il écrive le script, et que ta variable `MISTRAL_API_KEY` soit définie dans l’environnement.[[1]](https://mcpmarket.com/tools/skills/pdf-text-extraction-for-llms)
En pratique, tu peux lui donner une consigne du genre : “Écris un script Python qui parcourt `pdfs/`, envoie chaque PDF à Mistral OCR, et écrit un `.md` dans `markdown/`”. Comme l’API OCR supporte la sélection de pages, l’extraction d’images en base64, les tableaux en Markdown ou HTML, et renvoie le Markdown page par page, Claude Code peut aussi te générer une version plus avancée avec options CLI.[[0]](https://github.com/franckalbinet/mistocr)

## Script minimal

Voici une base simple en Python, adaptée à Claude Code et à un usage local :

```python
import os
import base64
from pathlib import Path
from mistralai import Mistral

client = Mistral(api_key=os.environ["MISTRAL_API_KEY"])

def pdf_to_markdown(pdf_path: str, out_dir: str = "markdown"):
    pdf_path = Path(pdf_path)
    out_dir = Path(out_dir)
    out_dir.mkdir(parents=True, exist_ok=True)

    data = pdf_path.read_bytes()
    b64 = base64.b64encode(data).decode("utf-8")
    data_uri = f"data:application/pdf;base64,{b64}"

    resp = client.ocr.process(
        model="mistral-ocr-latest",
        document={
            "type": "document_url",
            "document_url": data_uri
        },
        table_format="markdown",
        include_image_base64=False,
    )

    md = "\n\n".join(page.markdown for page in resp.pages if page.markdown)
    out_file = out_dir / f"{pdf_path.stem}.md"
    out_file.write_text(md, encoding="utf-8")
    return out_file

if __name__ == "__main__":
    src = Path("pdfs")
    for pdf in src.glob("*.pdf"):
        out = pdf_to_markdown(pdf)
        print(f"OK -> {out}")
```

Ce script suit le modèle documenté par l’API OCR : appel à `client.ocr.process`, document de type `document_url`, et récupération du Markdown via `pages[].markdown`. L’API permet aussi `table_format="markdown"` et `pages` pour limiter le traitement à certaines pages.[[0]](https://github.com/franckalbinet/mistocr)

## Version batch

Si tu veux l’intégrer proprement à Claude Code pour des lots, demande-lui de générer un flux en deux étapes :  
1. créer un `batch_file.jsonl` avec une entrée par PDF,  
2. lancer un job batch et transformer le fichier de sortie en un `.md` par document.[[1]](https://mcpmarket.com/tools/skills/pdf-text-extraction-for-llms)

Chaque ligne JSONL doit contenir un `custom_id` et un `body` avec le `document` à envoyer à `/v1/ocr`, exactement comme dans le cookbook batch. Ensuite, il faut uploader ce fichier avec `purpose="batch"`, créer un job sur `endpoint="/v1/ocr"`, puis télécharger `retrieved_job.output_file` quand le statut n’est plus `QUEUED` ou `RUNNING`.[[1]](https://mcpmarket.com/tools/skills/pdf-text-extraction-for-llms)

## Recommandation pratique

Pour Claude Code, je te conseille ce découpage :  
- mode **simple** pour 1 à 20 PDFs, avec appels OCR unitaires et sortie directe en `.md`;[[0]](https://github.com/franckalbinet/mistocr)
- mode **batch** pour des corpus plus gros, avec JSONL + polling + récupération des résultats;[[1]](https://mcpmarket.com/tools/skills/pdf-text-extraction-for-llms)
- post-traitement local ensuite, par exemple fusion des pages, nettoyage des titres, suppression des césures et normalisation des tableaux en Markdown. Le fait que Mistral renvoie déjà du Markdown structuré réduit fortement le travail de nettoyage par rapport à un OCR brut.[[3]](https://pypi.org/project/mistocr/0.1.5/)[[4]](https://github.com/D-Diaa/mistral-ocr-mcp/blob/main/server.py)

Exemple de prompt à donner à Claude Code :  
- “Dans ce repo, crée un script `scripts/pdf2md.py` qui lit les PDFs de `./pdfs`, appelle Mistral OCR, concatène `response.pages[].markdown`, et écrit un fichier `.md` par PDF dans `./out`.”[[0]](https://github.com/franckalbinet/mistocr)
- “Ajoute une option `--batch` qui génère un JSONL, le soumet au Batch API Mistral sur `/v1/ocr`, attend la fin du job, puis écrit un Markdown par `custom_id`.”[[1]](https://mcpmarket.com/tools/skills/pdf-text-extraction-for-llms)

Si tu veux, je peux te préparer directement un workflow Claude Code complet, avec :
1. un script Python prêt à l’emploi,  
2. une version batch,  
3. un prompt Claude Code optimisé pour générer et maintenir ce pipeline.

Oui : le plus simple avec Claude Code est de faire de Mistral OCR un **outil externe** dans ton workflow, puis de laisser Claude Code orchestrer soit un script Python, soit une commande CLI qui convertit chaque PDF en `.md`. Le point clé est que l’API OCR de Mistral renvoie déjà du Markdown par page via `response.pages[i].markdown`, et le cookbook batch montre comment soumettre un fichier JSONL à `/v1/ocr` pour traiter beaucoup de documents à coût réduit.[[0]](https://github.com/franckalbinet/mistocr)[[1]](https://mcpmarket.com/tools/skills/pdf-text-extraction-for-llms)

## Principe

Pour un PDF, tu peux appeler directement `client.ocr.process(...)` avec `model="mistral-ocr-latest"` et un document de type `document_url`, puis concaténer les `pages[].markdown` dans un seul fichier Markdown.[[2]](https://docs.mistral.ai/api/endpoint/ocr)[[0]](https://github.com/franckalbinet/mistocr)
Pour beaucoup de PDFs, le cookbook recommande le Batch API : on prépare un JSONL, on l’upload, on crée un job `client.batch.jobs.create(..., endpoint="/v1/ocr")`, puis on récupère le fichier de sortie une fois le job terminé. Le cookbook précise aussi que le batch réduit le coût d’environ 50 % par rapport aux appels unitaires.[[1]](https://mcpmarket.com/tools/skills/pdf-text-extraction-for-llms)

## Avec Claude Code

Le plus naturel dans Claude Code est de lui demander de générer un petit script, par exemple `pdf2md.py`, que tu exécutes dans ton repo local. Claude Code n’a pas besoin d’un connecteur spécial pour ça : il suffit qu’il voie tes PDFs, qu’il écrive le script, et que ta variable `MISTRAL_API_KEY` soit définie dans l’environnement.[[1]](https://mcpmarket.com/tools/skills/pdf-text-extraction-for-llms)
En pratique, tu peux lui donner une consigne du genre : “Écris un script Python qui parcourt `pdfs/`, envoie chaque PDF à Mistral OCR, et écrit un `.md` dans `markdown/`”. Comme l’API OCR supporte la sélection de pages, l’extraction d’images en base64, les tableaux en Markdown ou HTML, et renvoie le Markdown page par page, Claude Code peut aussi te générer une version plus avancée avec options CLI.[[0]](https://github.com/franckalbinet/mistocr)

## Script minimal

Voici une base simple en Python, adaptée à Claude Code et à un usage local :

```python
import os
import base64
from pathlib import Path
from mistralai import Mistral

client = Mistral(api_key=os.environ["MISTRAL_API_KEY"])

def pdf_to_markdown(pdf_path: str, out_dir: str = "markdown"):
    pdf_path = Path(pdf_path)
    out_dir = Path(out_dir)
    out_dir.mkdir(parents=True, exist_ok=True)

    data = pdf_path.read_bytes()
    b64 = base64.b64encode(data).decode("utf-8")
    data_uri = f"data:application/pdf;base64,{b64}"

    resp = client.ocr.process(
        model="mistral-ocr-latest",
        document={
            "type": "document_url",
            "document_url": data_uri
        },
        table_format="markdown",
        include_image_base64=False,
    )

    md = "\n\n".join(page.markdown for page in resp.pages if page.markdown)
    out_file = out_dir / f"{pdf_path.stem}.md"
    out_file.write_text(md, encoding="utf-8")
    return out_file

if __name__ == "__main__":
    src = Path("pdfs")
    for pdf in src.glob("*.pdf"):
        out = pdf_to_markdown(pdf)
        print(f"OK -> {out}")
```

Ce script suit le modèle documenté par l’API OCR : appel à `client.ocr.process`, document de type `document_url`, et récupération du Markdown via `pages[].markdown`. L’API permet aussi `table_format="markdown"` et `pages` pour limiter le traitement à certaines pages.[[0]](https://github.com/franckalbinet/mistocr)

## Version batch

Si tu veux l’intégrer proprement à Claude Code pour des lots, demande-lui de générer un flux en deux étapes :  
1. créer un `batch_file.jsonl` avec une entrée par PDF,  
2. lancer un job batch et transformer le fichier de sortie en un `.md` par document.[[1]](https://mcpmarket.com/tools/skills/pdf-text-extraction-for-llms)

Chaque ligne JSONL doit contenir un `custom_id` et un `body` avec le `document` à envoyer à `/v1/ocr`, exactement comme dans le cookbook batch. Ensuite, il faut uploader ce fichier avec `purpose="batch"`, créer un job sur `endpoint="/v1/ocr"`, puis télécharger `retrieved_job.output_file` quand le statut n’est plus `QUEUED` ou `RUNNING`.[[1]](https://mcpmarket.com/tools/skills/pdf-text-extraction-for-llms)

## Recommandation pratique

Pour Claude Code, je te conseille ce découpage :  
- mode **simple** pour 1 à 20 PDFs, avec appels OCR unitaires et sortie directe en `.md`;[[0]](https://github.com/franckalbinet/mistocr)
- mode **batch** pour des corpus plus gros, avec JSONL + polling + récupération des résultats;[[1]](https://mcpmarket.com/tools/skills/pdf-text-extraction-for-llms)
- post-traitement local ensuite, par exemple fusion des pages, nettoyage des titres, suppression des césures et normalisation des tableaux en Markdown. Le fait que Mistral renvoie déjà du Markdown structuré réduit fortement le travail de nettoyage par rapport à un OCR brut.[[3]](https://pypi.org/project/mistocr/0.1.5/)[[4]](https://github.com/D-Diaa/mistral-ocr-mcp/blob/main/server.py)

Exemple de prompt à donner à Claude Code :  
- “Dans ce repo, crée un script `scripts/pdf2md.py` qui lit les PDFs de `./pdfs`, appelle Mistral OCR, concatène `response.pages[].markdown`, et écrit un fichier `.md` par PDF dans `./out`.”[[0]](https://github.com/franckalbinet/mistocr)
- “Ajoute une option `--batch` qui génère un JSONL, le soumet au Batch API Mistral sur `/v1/ocr`, attend la fin du job, puis écrit un Markdown par `custom_id`.”[[1]](https://mcpmarket.com/tools/skills/pdf-text-extraction-for-llms)

Si tu veux, je peux te préparer directement un workflow Claude Code complet, avec :
1. un script Python prêt à l’emploi,  
2. une version batch,  
3. un prompt Claude Code optimisé pour générer et maintenir ce pipeline.

---

# you asked

Est ce que le mode batch est économique pour dix ou vingt PDF de 200 ou 300 pages chacun?

---

# perplexity response

Pour 10–20 PDF de 200–300 pages chacun, le mode **batch est justement conçu pour être économique**, et à ces volumes il commence déjà à être intéressant.

## Tarifs OCR vs batch

Les articles et docs de Mistral indiquent une tarification autour de **1 $ pour 1 000 pages en mode standard**, et **environ 1 $ pour 2 000 pages en mode batch**, soit un coût divisé par deux à pages égales.[[0]](https://www.lemagit.fr/actualites/366620509/Mistral-tente-de-faire-bouger-les-lignes-de-lOCR)[[1]](https://www.silicon.fr/Thematique/data-ia-1372/Breves/modele-special-ocr-mistral-ai-468530.htm)
Les cookbooks OCR de Mistral mentionnent explicitement que le Batch API est facturé à un tarif plus bas par page que les appels unitaires, avec des gains d’environ 50 % sur les gros volumes.[[2]](https://www.solutions-numeriques.com/chez-mistral-ai-locr-gagne-en-puissance-mais-pose-deja-la-question-des-couts/)[[0]](https://www.lemagit.fr/actualites/366620509/Mistral-tente-de-faire-bouger-les-lignes-de-lOCR)

Si on prend ton cas :  
- 10 PDF × 250 pages ≈ 2 500 pages  
- 20 PDF × 250 pages ≈ 5 000 pages  

En ordre de grandeur :  
- en **mode standard** (1 $ / 1 000 pages), on serait autour de 2,5–5 $ pour cet ensemble;[[1]](https://www.silicon.fr/Thematique/data-ia-1372/Breves/modele-special-ocr-mistral-ai-468530.htm)
- en **mode batch** (1 $ / 2 000 pages), on serait plutôt autour de 1,25–2,5 $ pour le même volume.[[0]](https://www.lemagit.fr/actualites/366620509/Mistral-tente-de-faire-bouger-les-lignes-de-lOCR)

Donc même pour “seulement” 10–20 documents mais très épais, le batch commence déjà à te diviser la facture par ~2, tout en te simplifiant la gestion des jobs.

## Autres facteurs à considérer

- Le batch limite aussi la surcharge réseau et le nombre d’appels HTTP individuels, ce qui se marie bien avec un workflow Claude Code qui envoie un JSONL et récupère un résultat unique.[[3]](https://www.datacamp.com/fr/tutorial/mistral-ocr)[[4]](https://mistral.ai/fr/news/ocr-4/)
- La contrainte pratique, c’est de respecter les limites par document (taille du fichier, nombre de pages) et de gérer le polling du job batch, mais une fois ton script en place, tu peux lancer un lot de “gros” PDFs sans te soucier de la granularité des appels.[[4]](https://mistral.ai/fr/news/ocr-4/)[[0]](https://www.lemagit.fr/actualites/366620509/Mistral-tente-de-faire-bouger-les-lignes-de-lOCR)

En résumé : pour quelques petits PDFs, le batch ne change pas grand-chose; pour 10–20 PDFs de 200–300 pages, le batch est déjà intéressant **économiquement** et **opérationnellement**, surtout si tu automatises tout via un script que Claude Code gère.[[1]](https://www.silicon.fr/Thematique/data-ia-1372/Breves/modele-special-ocr-mistral-ai-468530.htm)[[0]](https://www.lemagit.fr/actualites/366620509/Mistral-tente-de-faire-bouger-les-lignes-de-lOCR)

Tu envisages plutôt des traitements ponctuels de corpus (une fois de temps en temps), ou un pipeline récurrent où tu aurais régulièrement ce genre de volume à passer en OCR ?

Pour 10–20 PDF de 200–300 pages chacun, le mode **batch est justement conçu pour être économique**, et à ces volumes il commence déjà à être intéressant.

## Tarifs OCR vs batch

Les articles et docs de Mistral indiquent une tarification autour de **1 $ pour 1 000 pages en mode standard**, et **environ 1 $ pour 2 000 pages en mode batch**, soit un coût divisé par deux à pages égales.[[0]](https://www.lemagit.fr/actualites/366620509/Mistral-tente-de-faire-bouger-les-lignes-de-lOCR)[[1]](https://www.silicon.fr/Thematique/data-ia-1372/Breves/modele-special-ocr-mistral-ai-468530.htm)
Les cookbooks OCR de Mistral mentionnent explicitement que le Batch API est facturé à un tarif plus bas par page que les appels unitaires, avec des gains d’environ 50 % sur les gros volumes.[[2]](https://www.solutions-numeriques.com/chez-mistral-ai-locr-gagne-en-puissance-mais-pose-deja-la-question-des-couts/)[[0]](https://www.lemagit.fr/actualites/366620509/Mistral-tente-de-faire-bouger-les-lignes-de-lOCR)

Si on prend ton cas :  
- 10 PDF × 250 pages ≈ 2 500 pages  
- 20 PDF × 250 pages ≈ 5 000 pages  

En ordre de grandeur :  
- en **mode standard** (1 $ / 1 000 pages), on serait autour de 2,5–5 $ pour cet ensemble;[[1]](https://www.silicon.fr/Thematique/data-ia-1372/Breves/modele-special-ocr-mistral-ai-468530.htm)
- en **mode batch** (1 $ / 2 000 pages), on serait plutôt autour de 1,25–2,5 $ pour le même volume.[[0]](https://www.lemagit.fr/actualites/366620509/Mistral-tente-de-faire-bouger-les-lignes-de-lOCR)

Donc même pour “seulement” 10–20 documents mais très épais, le batch commence déjà à te diviser la facture par ~2, tout en te simplifiant la gestion des jobs.

## Autres facteurs à considérer

- Le batch limite aussi la surcharge réseau et le nombre d’appels HTTP individuels, ce qui se marie bien avec un workflow Claude Code qui envoie un JSONL et récupère un résultat unique.[[3]](https://www.datacamp.com/fr/tutorial/mistral-ocr)[[4]](https://mistral.ai/fr/news/ocr-4/)
- La contrainte pratique, c’est de respecter les limites par document (taille du fichier, nombre de pages) et de gérer le polling du job batch, mais une fois ton script en place, tu peux lancer un lot de “gros” PDFs sans te soucier de la granularité des appels.[[4]](https://mistral.ai/fr/news/ocr-4/)[[0]](https://www.lemagit.fr/actualites/366620509/Mistral-tente-de-faire-bouger-les-lignes-de-lOCR)

En résumé : pour quelques petits PDFs, le batch ne change pas grand-chose; pour 10–20 PDFs de 200–300 pages, le batch est déjà intéressant **économiquement** et **opérationnellement**, surtout si tu automatises tout via un script que Claude Code gère.[[1]](https://www.silicon.fr/Thematique/data-ia-1372/Breves/modele-special-ocr-mistral-ai-468530.htm)[[0]](https://www.lemagit.fr/actualites/366620509/Mistral-tente-de-faire-bouger-les-lignes-de-lOCR)

Tu envisages plutôt des traitements ponctuels de corpus (une fois de temps en temps), ou un pipeline récurrent où tu aurais régulièrement ce genre de volume à passer en OCR ?

---

# you asked

Est-ce que le modèle peut-être self hosted enlocal

---

# perplexity response

Oui, le modèle Mistral OCR peut être **self‑hosted**, mais aujourd’hui c’est surtout la génération récente **Mistral OCR 4** qui est pensée pour ça, avec un déploiement en conteneur sur ton infra (on‑prem ou cloud privé).[[0]](https://mistral.ai/fr/news/ocr-4/)[[1]](https://koul.io/blog/mistral-lance-ocr-4-ia)

## Ce que dit Mistral sur l’auto‑hébergement

Mistral présente OCR 4 comme un moteur d’OCR “self‑hosted” : tu peux le déployer dans un **unique conteneur** (Docker/Kubernetes), sur ton propre serveur, tout en gardant les mêmes fonctionnalités que l’API managée (170 langues, bounding boxes, types de blocs, etc.).[[2]](https://ai-master.dev/article/mistral-ocr-4-locr-state-of-the-art-qui-parle-170-langues-genere-des-bounding-bo)[[0]](https://mistral.ai/fr/news/ocr-4/)
Les articles techniques publiés fin juin 2026 insistent justement sur l’usage **on‑premise** pour la confidentialité, l’intégration aux SI existants et la maîtrise des coûts.[[1]](https://koul.io/blog/mistral-lance-ocr-4-ia)[[3]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)

Concrètement, Mistral positionne ses modèles comme “du cloud à la périphérie”, avec la possibilité de les déployer sur n’importe quelle plateforme, via des images et licences dédiées pour les cas self‑host.[[4]](https://mistral.ai/fr/models/)
Pour OCR 4, des guides montrent un déploiement via un conteneur exposant une API HTTP compatible avec l’API publique, ce qui permet de garder le même code client (Python, CLI, etc.) en changeant juste l’URL et le schéma d’authentification.[[3]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)[[1]](https://koul.io/blog/mistral-lance-ocr-4-ia)

## Local “perso” vs on‑prem entreprise

- Sur un **serveur perso** (NUC, mini‑PC, machine GPU), c’est techniquement faisable si tu peux tirer le conteneur adéquat et si tu as la capacité matérielle (GPU ou CPU costaud, selon le profil du modèle), mais la licence et le contrat sont en général orientés entreprise.[[3]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)
- Sur une **infra on‑prem d’entreprise** (cluster Kubernetes, VM GPU), le cas d’usage est clairement prévu : conteneur OCR 4, API interne, éventuellement derrière un gateway; c’est exactement le scénario mis en avant par les intégrateurs et Mistral.[[0]](https://mistral.ai/fr/news/ocr-4/)[[4]](https://mistral.ai/fr/models/)[[3]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)

Donc : oui, l’OCR Mistral est auto‑hébergeable; la marche à franchir est surtout **contractuelle** (accès au modèle self‑hosted) et **matérielle** (capacité GPU/CPU), pas technique.[[2]](https://ai-master.dev/article/mistral-ocr-4-locr-state-of-the-art-qui-parle-170-langues-genere-des-bounding-bo)[[0]](https://mistral.ai/fr/news/ocr-4/)[[3]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)

Tu viserais plutôt un déploiement “maison” sur une seule machine (type serveur Linux avec Docker), ou une intégration dans une infra on‑prem plus classique (Kubernetes/GPU partagé) ?

Oui, le modèle Mistral OCR peut être **self‑hosted**, mais aujourd’hui c’est surtout la génération récente **Mistral OCR 4** qui est pensée pour ça, avec un déploiement en conteneur sur ton infra (on‑prem ou cloud privé).[[0]](https://mistral.ai/fr/news/ocr-4/)[[1]](https://koul.io/blog/mistral-lance-ocr-4-ia)

## Ce que dit Mistral sur l’auto‑hébergement

Mistral présente OCR 4 comme un moteur d’OCR “self‑hosted” : tu peux le déployer dans un **unique conteneur** (Docker/Kubernetes), sur ton propre serveur, tout en gardant les mêmes fonctionnalités que l’API managée (170 langues, bounding boxes, types de blocs, etc.).[[2]](https://ai-master.dev/article/mistral-ocr-4-locr-state-of-the-art-qui-parle-170-langues-genere-des-bounding-bo)[[0]](https://mistral.ai/fr/news/ocr-4/)
Les articles techniques publiés fin juin 2026 insistent justement sur l’usage **on‑premise** pour la confidentialité, l’intégration aux SI existants et la maîtrise des coûts.[[1]](https://koul.io/blog/mistral-lance-ocr-4-ia)[[3]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)

Concrètement, Mistral positionne ses modèles comme “du cloud à la périphérie”, avec la possibilité de les déployer sur n’importe quelle plateforme, via des images et licences dédiées pour les cas self‑host.[[4]](https://mistral.ai/fr/models/)
Pour OCR 4, des guides montrent un déploiement via un conteneur exposant une API HTTP compatible avec l’API publique, ce qui permet de garder le même code client (Python, CLI, etc.) en changeant juste l’URL et le schéma d’authentification.[[3]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)[[1]](https://koul.io/blog/mistral-lance-ocr-4-ia)

## Local “perso” vs on‑prem entreprise

- Sur un **serveur perso** (NUC, mini‑PC, machine GPU), c’est techniquement faisable si tu peux tirer le conteneur adéquat et si tu as la capacité matérielle (GPU ou CPU costaud, selon le profil du modèle), mais la licence et le contrat sont en général orientés entreprise.[[3]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)
- Sur une **infra on‑prem d’entreprise** (cluster Kubernetes, VM GPU), le cas d’usage est clairement prévu : conteneur OCR 4, API interne, éventuellement derrière un gateway; c’est exactement le scénario mis en avant par les intégrateurs et Mistral.[[0]](https://mistral.ai/fr/news/ocr-4/)[[4]](https://mistral.ai/fr/models/)[[3]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)

Donc : oui, l’OCR Mistral est auto‑hébergeable; la marche à franchir est surtout **contractuelle** (accès au modèle self‑hosted) et **matérielle** (capacité GPU/CPU), pas technique.[[2]](https://ai-master.dev/article/mistral-ocr-4-locr-state-of-the-art-qui-parle-170-langues-genere-des-bounding-bo)[[0]](https://mistral.ai/fr/news/ocr-4/)[[3]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)

Tu viserais plutôt un déploiement “maison” sur une seule machine (type serveur Linux avec Docker), ou une intégration dans une infra on‑prem plus classique (Kubernetes/GPU partagé) ?

---

# you asked

Quelle puissance machine ?

---

# perplexity response

Pour l’instant, Mistral ne publie pas un “tableau officiel” très détaillé comme pour certains LLM open‑source, mais les retours sur OCR 4 self‑hosted convergent vers une machine de **classe serveur GPU** plutôt qu’un simple laptop.[[0]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)[[1]](https://i10x.ai/news/mistral-ocr-4-self-hosted-enterprise-ocr)

## Ordre de grandeur pour un serveur “maison”

Les intégrateurs qui ont testé OCR 4 on‑prem parlent en pratique de configurations de ce type :[[1]](https://i10x.ai/news/mistral-ocr-4-self-hosted-enterprise-ocr)[[0]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)

- **GPU** : une carte type NVIDIA A10/A40, L4 ou RTX haut de gamme (24 Go VRAM et plus) pour du débit confortable; pour des volumes modestes, une 12–16 Go reste possible mais tu sacrifies du throughput.  
- **CPU** : 8–16 vCPU (Xeon, EPYC ou équivalent) pour alimenter le pipeline d’I/O, décompression PDF, pré‑ et post‑traitement (JSON, Markdown, etc.).  
- **RAM** : 32–64 Go pour absorber les buffers d’images/pages et la pile Docker/Kubernetes sans swap.  
- **Stockage** : SSD NVMe (quelques centaines de Go) si tu stockes les PDFs + les sorties Markdown et les logs d’audit.  

Les guides “self‑hosted Mistral OCR” qui montrent un déploiement Docker sur une seule machine Linux partent typiquement d’une instance avec **au moins 1 GPU**, Docker et Python 3, et mettent l’accent sur la stabilité de la VRAM plus que sur la RAM.[[2]](https://www.youtube.com/watch?v=sP9O5GeYQpQ)[[1]](https://i10x.ai/news/mistral-ocr-4-self-hosted-enterprise-ocr)

## Pour 10–20 gros PDFs

Dans ton scénario (10–20 PDFs de 200–300 pages) :  

- sur une **machine GPU unique** (genre RTX 4090 / 3090 / 4080 Super avec 24 Go), tu peux traiter ces lots de façon séquentielle ou avec un peu de parallélisme, en gardant des latences raisonnables;[[1]](https://i10x.ai/news/mistral-ocr-4-self-hosted-enterprise-ocr)
- sur une **infra plus solide** (A10/A40 sur un serveur, ou plusieurs GPU), tu peux envisager un pipeline récurrent avec batchs simultanés, intégrés à ton stack data (Airbyte, dbt, etc.).[[0]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)[[1]](https://i10x.ai/news/mistral-ocr-4-self-hosted-enterprise-ocr)

Si tu restes en **CPU‑only**, ce sera surtout pour des tests ou des petits volumes : le coût en temps de traitement devient vite prohibitif pour des milliers de pages, même si ça reste faisable techniquement.[[3]](https://www.lvlup.fr/ressources/intelligence-artificielle/large-language-models/open-source-self-hosted)[[0]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)

Vu ta stack (Fedora, Linux, Ollama, etc.), tu as déjà du GPU à dispo, ou tu envisages plutôt une première expérimentation sur un serveur CPU‑only avant de passer à une machine GPU dédiée ?

Pour l’instant, Mistral ne publie pas un “tableau officiel” très détaillé comme pour certains LLM open‑source, mais les retours sur OCR 4 self‑hosted convergent vers une machine de **classe serveur GPU** plutôt qu’un simple laptop.[[0]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)[[1]](https://i10x.ai/news/mistral-ocr-4-self-hosted-enterprise-ocr)

## Ordre de grandeur pour un serveur “maison”

Les intégrateurs qui ont testé OCR 4 on‑prem parlent en pratique de configurations de ce type :[[1]](https://i10x.ai/news/mistral-ocr-4-self-hosted-enterprise-ocr)[[0]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)

- **GPU** : une carte type NVIDIA A10/A40, L4 ou RTX haut de gamme (24 Go VRAM et plus) pour du débit confortable; pour des volumes modestes, une 12–16 Go reste possible mais tu sacrifies du throughput.  
- **CPU** : 8–16 vCPU (Xeon, EPYC ou équivalent) pour alimenter le pipeline d’I/O, décompression PDF, pré‑ et post‑traitement (JSON, Markdown, etc.).  
- **RAM** : 32–64 Go pour absorber les buffers d’images/pages et la pile Docker/Kubernetes sans swap.  
- **Stockage** : SSD NVMe (quelques centaines de Go) si tu stockes les PDFs + les sorties Markdown et les logs d’audit.  

Les guides “self‑hosted Mistral OCR” qui montrent un déploiement Docker sur une seule machine Linux partent typiquement d’une instance avec **au moins 1 GPU**, Docker et Python 3, et mettent l’accent sur la stabilité de la VRAM plus que sur la RAM.[[2]](https://www.youtube.com/watch?v=sP9O5GeYQpQ)[[1]](https://i10x.ai/news/mistral-ocr-4-self-hosted-enterprise-ocr)

## Pour 10–20 gros PDFs

Dans ton scénario (10–20 PDFs de 200–300 pages) :  

- sur une **machine GPU unique** (genre RTX 4090 / 3090 / 4080 Super avec 24 Go), tu peux traiter ces lots de façon séquentielle ou avec un peu de parallélisme, en gardant des latences raisonnables;[[1]](https://i10x.ai/news/mistral-ocr-4-self-hosted-enterprise-ocr)
- sur une **infra plus solide** (A10/A40 sur un serveur, ou plusieurs GPU), tu peux envisager un pipeline récurrent avec batchs simultanés, intégrés à ton stack data (Airbyte, dbt, etc.).[[0]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)[[1]](https://i10x.ai/news/mistral-ocr-4-self-hosted-enterprise-ocr)

Si tu restes en **CPU‑only**, ce sera surtout pour des tests ou des petits volumes : le coût en temps de traitement devient vite prohibitif pour des milliers de pages, même si ça reste faisable techniquement.[[3]](https://www.lvlup.fr/ressources/intelligence-artificielle/large-language-models/open-source-self-hosted)[[0]](https://www.genee.tech/blog/mistral-ocr-4-traitement-documentaire-on-premise-enterprise-2026)

Vu ta stack (Fedora, Linux, Ollama, etc.), tu as déjà du GPU à dispo, ou tu envisages plutôt une première expérimentation sur un serveur CPU‑only avant de passer à une machine GPU dédiée ?

---

# you asked

Je vais faire un petit utilitaire en go pour reconnaître tous les PDF dans un répertoire récursif et créer un markdown aussi qualitatif que possible pour chaque PDF, à côté de celui ci avec le même nom, en detectant ceux qui sont déjà processés pour ne pas le refaire, et en en faisant en mode batch. 

Rédige une spec technique complète

---

# perplexity response

# Spécification technique — utilitaire Go de conversion récursive PDF → Markdown via Mistral OCR Batch

## Objectif

Concevoir un utilitaire en Go, orienté ligne de commande, capable de parcourir récursivement un répertoire, de détecter tous les fichiers PDF, de soumettre ceux qui ne sont pas encore traités à l’OCR de Mistral en mode batch, puis de générer pour chaque PDF un fichier Markdown placé à côté du document source avec le même nom de base et l’extension `.md`.[[0]](https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr)[[1]](https://docs.mistral.ai/studio-api/batch-processing)

L’outil doit privilégier la **qualité du Markdown produit** plutôt que le simple débit, tout en restant idempotent, relançable, observable et sûr face aux interruptions, aux erreurs réseau et aux traitements partiels.[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)[[3]](https://github.com/D-Diaa/mistral-ocr-mcp/blob/main/server.py)[[0]](https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr)

## Portée fonctionnelle

Le périmètre cible est le suivant :

- Entrée : un répertoire racine local.
- Découverte : parcours récursif des fichiers `*.pdf`.
- Filtrage : exclusion configurable de certains chemins, sous-répertoires ou fichiers déjà traités.
- Traitement OCR : utilisation de l’API Mistral OCR en mode batch avec `endpoint="/v1/ocr"` et un fichier JSONL contenant une requête par document.[[1]](https://docs.mistral.ai/studio-api/batch-processing)[[4]](https://docs.mistral.ai/api/endpoint/batch)[[0]](https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr)
- Sortie principale : un fichier Markdown `nom_du_fichier.md` à côté de `nom_du_fichier.pdf`.
- Sorties secondaires : manifest local, checkpoints, logs structurés, éventuellement un fichier d’erreurs par document.
- Reprise : capacité à relancer l’outil sans retraiter les documents déjà convertis avec succès.

Hors périmètre pour la V1 :

- Interface graphique.
- Traitement distribué multi-machines.
- Réécriture sémantique profonde du contenu extrait.
- OCR de formats autres que PDF.

## Contraintes externes

Le mode batch Mistral repose sur la génération d’un fichier JSONL dans lequel chaque ligne représente une requête avec un `custom_id` unique et un `body` contenant les paramètres de l’appel OCR.[[5]](https://github.com/mistralai/cookbook/blob/main/mistral/ocr/batch_ocr.ipynb)[[1]](https://docs.mistral.ai/studio-api/batch-processing)

L’API OCR fournit, pour chaque page, un champ `markdown`; les tableaux peuvent être demandés au format Markdown via `table_format="markdown"`, et les images peuvent être incluses en base64 avec `include_image_base64=True` si l’on souhaite enrichir ou reconstruire certaines sections du document.[[3]](https://github.com/D-Diaa/mistral-ocr-mcp/blob/main/server.py)[[6]](https://stackoverflow.com/questions/79496121/mistral-ai-ocr-not-returning-anything-useful)[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

Le cookbook batch de Mistral recommande explicitement ce mode pour traiter des lots de documents et indique qu’il permet une réduction de coût d’environ 50% par rapport au mode synchrone standard.[[0]](https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr)

## Objectifs non fonctionnels

### Qualité documentaire

Le fichier Markdown généré doit viser une restitution structurelle maximale à partir de la sortie OCR native :

- conservation des titres et sous-titres détectés ;
- conservation des listes ;
- conservation des tableaux en Markdown lorsqu’ils sont correctement reconstruits par l’API ;
- insertion contrôlée des séparateurs de pages ;
- normalisation des blancs, sauts de ligne, espaces insécables et fins de ligne.

Le principe directeur est de **préserver** la structure OCR issue de Mistral plutôt que de surcorriger agressivement le texte, car le champ `pages[].markdown` constitue déjà la représentation structurée la plus fidèle fournie par l’API.[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)[[3]](https://github.com/D-Diaa/mistral-ocr-mcp/blob/main/server.py)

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
- `--table-format` : `markdown` par défaut.[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)
- `--include-image-base64` : faux par défaut ; coûte plus lourd en sortie et en stockage.[[6]](https://stackoverflow.com/questions/79496121/mistral-ai-ocr-not-returning-anything-useful)[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)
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

Les documents à traiter sont regroupés en lots logiques. Chaque entrée JSONL doit posséder un `custom_id` unique permettant de faire le lien retour entre le résultat batch et le document local.[[1]](https://docs.mistral.ai/studio-api/batch-processing)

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

Cette structure correspond au schéma batch documenté par Mistral pour l’endpoint OCR.[[5]](https://github.com/mistralai/cookbook/blob/main/mistral/ocr/batch_ocr.ipynb)[[0]](https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr)[[1]](https://docs.mistral.ai/studio-api/batch-processing)

### 3. Upload et création du job

Le fichier JSONL doit être téléversé comme fichier de batch, puis associé à un job batch créé avec l’endpoint `/v1/ocr`.[[4]](https://docs.mistral.ai/api/endpoint/batch)[[0]](https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr)[[1]](https://docs.mistral.ai/studio-api/batch-processing)

Métadonnées recommandées sur le job :

- racine de scan ;
- timestamp ;
- version de l’outil ;
- nombre de documents ;
- config fingerprint.

### 4. Polling

Le client doit interroger périodiquement le statut du job jusqu’à état terminal : succès, erreur, annulation ou expiration.[[4]](https://docs.mistral.ai/api/endpoint/batch)[[1]](https://docs.mistral.ai/studio-api/batch-processing)

Le poller doit supporter :

- backoff progressif ;
- interruption utilisateur propre ;
- persistance de l’état du job pour reprise ultérieure.

### 5. Récupération des résultats

Une fois terminé, le fichier de sortie du batch doit être téléchargé et parsé. Chaque ligne de résultat doit être rattachée à son `custom_id` d’origine pour reconstituer le mapping document → réponse OCR.[[1]](https://docs.mistral.ai/studio-api/batch-processing)

### 6. Génération du Markdown

Le rendu final doit être basé sur la concaténation ordonnée des `pages[].markdown`, avec post-traitements prudents et déterministes.[[3]](https://github.com/D-Diaa/mistral-ocr-mcp/blob/main/server.py)[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

### 7. Écriture atomique et commit d’état

Le `.md` est écrit de façon atomique, puis l’état passe à `success` seulement après validation finale de l’écriture.

## Spécification de rendu Markdown

### Source de vérité

La source principale de rendu est le champ `pages[].markdown` renvoyé par l’API OCR.[[3]](https://github.com/D-Diaa/mistral-ocr-mcp/blob/main/server.py)[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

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

Le paramètre `table_format="markdown"` doit être activé par défaut afin de maximiser l’utilisabilité directe du contenu dans un pipeline de notes, RAG ou édition textuelle.[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

Si un tableau rendu est manifestement invalide au plan syntaxique Markdown, l’outil peut :

- soit le conserver tel quel pour fidélité maximale ;
- soit ajouter une annotation d’avertissement dans le `.ocr.json` ;
- mais ne doit pas “réinventer” librement la structure sans preuve suffisante.

### Images

`include_image_base64` doit rester désactivé par défaut, car il augmente le poids des réponses et n’est utile que si une stratégie spécifique de reconstruction d’illustrations est prévue.[[6]](https://stackoverflow.com/questions/79496121/mistral-ai-ocr-not-returning-anything-useful)[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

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
- récupération et parsing du fichier de sortie batch.[[4]](https://docs.mistral.ai/api/endpoint/batch)[[1]](https://docs.mistral.ai/studio-api/batch-processing)

Le payload OCR doit exposer au minimum :

- `model` ;
- `document` avec `type=document_url` et un data URI PDF ;
- `table_format` ;
- `include_image_base64`.[[3]](https://github.com/D-Diaa/mistral-ocr-mcp/blob/main/server.py)[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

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
3. les requêtes OCR sont envoyées en batch via JSONL et `endpoint="/v1/ocr"` ;[[0]](https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr)[[1]](https://docs.mistral.ai/studio-api/batch-processing)
4. chaque résultat est rapproché de son document source via `custom_id` ;[[1]](https://docs.mistral.ai/studio-api/batch-processing)
5. un fichier `.md` UTF-8 non vide est écrit à côté de chaque PDF réussi ;
6. une seconde exécution sans changement n’envoie aucun PDF déjà traité ;
7. une interruption puis reprise ne corrompt ni le manifest ni les `.md` ;
8. les tableaux sont demandés en Markdown ;[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)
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

Choix recommandé : `table_format=markdown`, `include_image_base64=false`, normalisation conservative, sidecar `.ocr.json` optionnel seulement.[[6]](https://stackoverflow.com/questions/79496121/mistral-ai-ocr-not-returning-anything-useful)[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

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

Le livrable final attendu est un binaire Go autonome qui transforme un corpus local de PDF en fichiers Markdown de haute qualité, relançable sans retraitement inutile, piloté en batch via Mistral OCR, avec un état local robuste et un comportement déterministe de bout en bout.[[0]](https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr)[[1]](https://docs.mistral.ai/studio-api/batch-processing)[[3]](https://github.com/D-Diaa/mistral-ocr-mcp/blob/main/server.py)

# Spécification technique — utilitaire Go de conversion récursive PDF → Markdown via Mistral OCR Batch

## Objectif

Concevoir un utilitaire en Go, orienté ligne de commande, capable de parcourir récursivement un répertoire, de détecter tous les fichiers PDF, de soumettre ceux qui ne sont pas encore traités à l’OCR de Mistral en mode batch, puis de générer pour chaque PDF un fichier Markdown placé à côté du document source avec le même nom de base et l’extension `.md`.[[0]](https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr)[[1]](https://docs.mistral.ai/studio-api/batch-processing)

L’outil doit privilégier la **qualité du Markdown produit** plutôt que le simple débit, tout en restant idempotent, relançable, observable et sûr face aux interruptions, aux erreurs réseau et aux traitements partiels.[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)[[3]](https://github.com/D-Diaa/mistral-ocr-mcp/blob/main/server.py)[[0]](https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr)

## Portée fonctionnelle

Le périmètre cible est le suivant :

- Entrée : un répertoire racine local.
- Découverte : parcours récursif des fichiers `*.pdf`.
- Filtrage : exclusion configurable de certains chemins, sous-répertoires ou fichiers déjà traités.
- Traitement OCR : utilisation de l’API Mistral OCR en mode batch avec `endpoint="/v1/ocr"` et un fichier JSONL contenant une requête par document.[[1]](https://docs.mistral.ai/studio-api/batch-processing)[[4]](https://docs.mistral.ai/api/endpoint/batch)[[0]](https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr)
- Sortie principale : un fichier Markdown `nom_du_fichier.md` à côté de `nom_du_fichier.pdf`.
- Sorties secondaires : manifest local, checkpoints, logs structurés, éventuellement un fichier d’erreurs par document.
- Reprise : capacité à relancer l’outil sans retraiter les documents déjà convertis avec succès.

Hors périmètre pour la V1 :

- Interface graphique.
- Traitement distribué multi-machines.
- Réécriture sémantique profonde du contenu extrait.
- OCR de formats autres que PDF.

## Contraintes externes

Le mode batch Mistral repose sur la génération d’un fichier JSONL dans lequel chaque ligne représente une requête avec un `custom_id` unique et un `body` contenant les paramètres de l’appel OCR.[[5]](https://github.com/mistralai/cookbook/blob/main/mistral/ocr/batch_ocr.ipynb)[[1]](https://docs.mistral.ai/studio-api/batch-processing)

L’API OCR fournit, pour chaque page, un champ `markdown`; les tableaux peuvent être demandés au format Markdown via `table_format="markdown"`, et les images peuvent être incluses en base64 avec `include_image_base64=True` si l’on souhaite enrichir ou reconstruire certaines sections du document.[[3]](https://github.com/D-Diaa/mistral-ocr-mcp/blob/main/server.py)[[6]](https://stackoverflow.com/questions/79496121/mistral-ai-ocr-not-returning-anything-useful)[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

Le cookbook batch de Mistral recommande explicitement ce mode pour traiter des lots de documents et indique qu’il permet une réduction de coût d’environ 50% par rapport au mode synchrone standard.[[0]](https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr)

## Objectifs non fonctionnels

### Qualité documentaire

Le fichier Markdown généré doit viser une restitution structurelle maximale à partir de la sortie OCR native :

- conservation des titres et sous-titres détectés ;
- conservation des listes ;
- conservation des tableaux en Markdown lorsqu’ils sont correctement reconstruits par l’API ;
- insertion contrôlée des séparateurs de pages ;
- normalisation des blancs, sauts de ligne, espaces insécables et fins de ligne.

Le principe directeur est de **préserver** la structure OCR issue de Mistral plutôt que de surcorriger agressivement le texte, car le champ `pages[].markdown` constitue déjà la représentation structurée la plus fidèle fournie par l’API.[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)[[3]](https://github.com/D-Diaa/mistral-ocr-mcp/blob/main/server.py)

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
- `--table-format` : `markdown` par défaut.[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)
- `--include-image-base64` : faux par défaut ; coûte plus lourd en sortie et en stockage.[[6]](https://stackoverflow.com/questions/79496121/mistral-ai-ocr-not-returning-anything-useful)[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)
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

Les documents à traiter sont regroupés en lots logiques. Chaque entrée JSONL doit posséder un `custom_id` unique permettant de faire le lien retour entre le résultat batch et le document local.[[1]](https://docs.mistral.ai/studio-api/batch-processing)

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

Cette structure correspond au schéma batch documenté par Mistral pour l’endpoint OCR.[[5]](https://github.com/mistralai/cookbook/blob/main/mistral/ocr/batch_ocr.ipynb)[[0]](https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr)[[1]](https://docs.mistral.ai/studio-api/batch-processing)

### 3. Upload et création du job

Le fichier JSONL doit être téléversé comme fichier de batch, puis associé à un job batch créé avec l’endpoint `/v1/ocr`.[[4]](https://docs.mistral.ai/api/endpoint/batch)[[0]](https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr)[[1]](https://docs.mistral.ai/studio-api/batch-processing)

Métadonnées recommandées sur le job :

- racine de scan ;
- timestamp ;
- version de l’outil ;
- nombre de documents ;
- config fingerprint.

### 4. Polling

Le client doit interroger périodiquement le statut du job jusqu’à état terminal : succès, erreur, annulation ou expiration.[[4]](https://docs.mistral.ai/api/endpoint/batch)[[1]](https://docs.mistral.ai/studio-api/batch-processing)

Le poller doit supporter :

- backoff progressif ;
- interruption utilisateur propre ;
- persistance de l’état du job pour reprise ultérieure.

### 5. Récupération des résultats

Une fois terminé, le fichier de sortie du batch doit être téléchargé et parsé. Chaque ligne de résultat doit être rattachée à son `custom_id` d’origine pour reconstituer le mapping document → réponse OCR.[[1]](https://docs.mistral.ai/studio-api/batch-processing)

### 6. Génération du Markdown

Le rendu final doit être basé sur la concaténation ordonnée des `pages[].markdown`, avec post-traitements prudents et déterministes.[[3]](https://github.com/D-Diaa/mistral-ocr-mcp/blob/main/server.py)[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

### 7. Écriture atomique et commit d’état

Le `.md` est écrit de façon atomique, puis l’état passe à `success` seulement après validation finale de l’écriture.

## Spécification de rendu Markdown

### Source de vérité

La source principale de rendu est le champ `pages[].markdown` renvoyé par l’API OCR.[[3]](https://github.com/D-Diaa/mistral-ocr-mcp/blob/main/server.py)[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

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

Le paramètre `table_format="markdown"` doit être activé par défaut afin de maximiser l’utilisabilité directe du contenu dans un pipeline de notes, RAG ou édition textuelle.[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

Si un tableau rendu est manifestement invalide au plan syntaxique Markdown, l’outil peut :

- soit le conserver tel quel pour fidélité maximale ;
- soit ajouter une annotation d’avertissement dans le `.ocr.json` ;
- mais ne doit pas “réinventer” librement la structure sans preuve suffisante.

### Images

`include_image_base64` doit rester désactivé par défaut, car il augmente le poids des réponses et n’est utile que si une stratégie spécifique de reconstruction d’illustrations est prévue.[[6]](https://stackoverflow.com/questions/79496121/mistral-ai-ocr-not-returning-anything-useful)[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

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
- récupération et parsing du fichier de sortie batch.[[4]](https://docs.mistral.ai/api/endpoint/batch)[[1]](https://docs.mistral.ai/studio-api/batch-processing)

Le payload OCR doit exposer au minimum :

- `model` ;
- `document` avec `type=document_url` et un data URI PDF ;
- `table_format` ;
- `include_image_base64`.[[3]](https://github.com/D-Diaa/mistral-ocr-mcp/blob/main/server.py)[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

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
3. les requêtes OCR sont envoyées en batch via JSONL et `endpoint="/v1/ocr"` ;[[0]](https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr)[[1]](https://docs.mistral.ai/studio-api/batch-processing)
4. chaque résultat est rapproché de son document source via `custom_id` ;[[1]](https://docs.mistral.ai/studio-api/batch-processing)
5. un fichier `.md` UTF-8 non vide est écrit à côté de chaque PDF réussi ;
6. une seconde exécution sans changement n’envoie aucun PDF déjà traité ;
7. une interruption puis reprise ne corrompt ni le manifest ni les `.md` ;
8. les tableaux sont demandés en Markdown ;[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)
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

Choix recommandé : `table_format=markdown`, `include_image_base64=false`, normalisation conservative, sidecar `.ocr.json` optionnel seulement.[[6]](https://stackoverflow.com/questions/79496121/mistral-ai-ocr-not-returning-anything-useful)[[2]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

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

Le livrable final attendu est un binaire Go autonome qui transforme un corpus local de PDF en fichiers Markdown de haute qualité, relançable sans retraitement inutile, piloté en batch via Mistral OCR, avec un état local robuste et un comportement déterministe de bout en bout.[[0]](https://docs.mistral.ai/resources/cookbooks/mistral-ocr-batch_ocr)[[1]](https://docs.mistral.ai/studio-api/batch-processing)[[3]](https://github.com/D-Diaa/mistral-ocr-mcp/blob/main/server.py)

---

# you asked

Quelques questions.

- Serait-il le raisonnable aussi de générer de l' Asciidoc ? 
- certains PDF ont une couche texte faut-il la détecter à l'avance pour éviter de faire de l'ocr dessus ? 
- faut-il prévoir de modulariser le provider de façon à pouvoir utiliser Mistral mais aussi d'autres fournisseurs si on a d'autres fournisseurs en ligne ou si on veut utiliser des fournisseurs locaux

---

# perplexity response

Oui aux trois, mais avec des nuances importantes : **Asciidoc en option, détection de couche texte oui, abstraction de provider oui**. Pour ton utilitaire, le meilleur design V1 est probablement : sortie canonique en Markdown, export Asciidoc secondaire, préflight PDF pour éviter l’OCR inutile, et une interface provider dès le départ pour ne pas te verrouiller à Mistral.[[0]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)[[1]](https://ocrmypdf.readthedocs.io/en/latest/advanced.html)[[2]](https://docs.mistral.ai/studio-api/batch-processing)

## Asciidoc

C’est raisonnable de prévoir **Asciidoc**, mais pas comme format primaire de l’OCR, parce que Mistral renvoie nativement du Markdown par page via `pages[].markdown` et les tableaux sont déjà pilotables avec `table_format="markdown"`.[[3]](https://docs.mistral.ai/studio-api/document-processing/basic_ocr)[[0]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)
Du coup, le bon compromis est : **format interne canonique = Markdown**, puis un renderer optionnel Markdown → Asciidoc pour les cas où tu veux intégrer le résultat dans une chaîne éditoriale Asciidoctor. Cela limite le couplage au provider et t’évite de “simuler” une sortie Asciidoc directement depuis l’OCR alors que la source structurée disponible est du Markdown.[[4]](https://mistral.ai/fr/news/mistral-ocr-3/)[[0]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

En pratique, j’ajouterais dans la spec :  
- `--format markdown|asciidoc|both`  
- stockage interne du rendu source en Markdown  
- conversion Asciidoc en second passage déterministe  
- avertissement explicite que certains tableaux complexes ou blocs spéciaux passeront mieux en Markdown qu’en Asciidoc selon la qualité OCR.[[1]](https://ocrmypdf.readthedocs.io/en/latest/advanced.html)[[0]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

## Couche texte

Oui, il faut **détecter à l’avance** si le PDF contient déjà une couche texte, au moins en mode heuristique, sinon tu vas payer pour OCRer des documents déjà exploitables. Les pratiques d’outils comme OCRmyPDF vont dans ce sens : quand du texte exploitable existe déjà, il est souvent préférable de le sauter ou de ne faire l’OCR que sur les pages réellement scannées.[[5]](https://manpages.debian.org/unstable/ocrmypdf/ocrmypdf.1.en.html)[[6]](https://github.com/ocrmypdf/OCRmyPDF/issues/903)[[1]](https://ocrmypdf.readthedocs.io/en/latest/advanced.html)

Le bon design n’est pas seulement binaire “texte ou OCR”, mais une stratégie à plusieurs modes :  
- `skip-if-text` : si le PDF a une couche texte suffisante, pas d’OCR ;[[6]](https://github.com/ocrmypdf/OCRmyPDF/issues/903)[[1]](https://ocrmypdf.readthedocs.io/en/latest/advanced.html)
- `prefer-text-layer` : extraire le texte natif si la qualité est suffisante, sinon OCR ;  
- `hybrid-per-page` : si possible plus tard, détecter les pages image-only et n’OCRer que celles-là, ce qui est une bonne pratique sur les PDFs mixtes.[[7]](https://community.adobe.com/t5/acrobat-services-api-discussions/ocr-pdfs-that-are-a-mix-of-text-and-images/td-p/12759899)[[8]](https://github.com/ocrmypdf/OCRmyPDF/issues/258)

Pour une V1 Go, je recommanderais un préflight simple :  
- détecter présence de texte extractible avec un parseur PDF ;  
- mesurer une qualité minimale, par exemple nombre de caractères, ratio imprimables, distribution par page ;  
- si le texte est abondant et propre, générer le `.md` depuis la couche texte ; sinon envoyer à l’OCR.  

Autrement dit, il faut distinguer :  
- **présence** d’une couche texte,  
- **qualité** de cette couche texte.  

Un PDF peut contenir une couche texte techniquement présente mais inutilisable, par exemple issue d’un ancien OCR bruité. Dans ce cas, la simple détection “has text” ne suffit pas.[[9]](https://github.com/paperless-ngx/paperless-ngx/issues/4724)[[6]](https://github.com/ocrmypdf/OCRmyPDF/issues/903)

## Abstraction provider

Oui, je te conseille fortement de **modulariser le provider dès maintenant**. Ton cas d’usage est typique d’un composant qui peut évoluer entre Mistral cloud, un autre fournisseur SaaS, ou un moteur local/on-prem. Mistral lui-même met en avant des variantes self-hosted pour OCR 4, ce qui renforce l’intérêt d’une architecture non verrouillée.[[2]](https://docs.mistral.ai/studio-api/batch-processing)[[10]](https://mistral.ai/news/ocr-4/)

Le point important est de ne pas abstraire “trop haut” ni “trop tôt”. Il faut une interface centrée sur ton domaine, pas sur tous les détails API des vendors. Par exemple :  

```go
type DocumentProvider interface {
    Name() string
    SupportsBatch() bool
    SubmitBatch(ctx context.Context, docs []DocumentJob, opts OCRRequestOptions) (BatchHandle, error)
    PollBatch(ctx context.Context, handle BatchHandle) (BatchStatus, error)
    FetchBatchResults(ctx context.Context, handle BatchHandle) ([]OCRResult, error)
    ProcessOne(ctx context.Context, doc DocumentJob, opts OCRRequestOptions) (OCRResult, error)
}
```

Et surtout un modèle de sortie **normalisé** côté application :  

```go
type OCRResult struct {
    DocumentID string
    Pages      []PageResult
    Metadata   ResultMetadata
    Warnings   []string
}

type PageResult struct {
    PageNumber int
    Markdown   string
    Confidence *float64
}
```

Comme ça, ton renderer Markdown/Asciidoc ne dépend pas directement de Mistral. Cette séparation est utile si tu veux plus tard brancher un provider local, ou comparer coût/qualité entre plusieurs OCR.[[10]](https://mistral.ai/news/ocr-4/)[[1]](https://ocrmypdf.readthedocs.io/en/latest/advanced.html)

## Recommandation d’architecture

Je mettrais ces couches dans la spec :  
- `source/preflight` : détection PDF, texte extractible, qualité, nombre de pages ;  
- `extractor/textlayer` : extraction texte natif ;  
- `provider/ocr` : Mistral et autres providers ;  
- `renderer/markdown` : rendu canonique ;  
- `renderer/asciidoc` : export secondaire ;  
- `policy/decision` : logique “texte natif vs OCR vs skip”.  

La décision par document pourrait ressembler à :  
1. préflight PDF ;  
2. si texte natif de bonne qualité, utiliser texte natif ;  
3. sinon si provider OCR activé, envoyer à l’OCR ;  
4. sinon marquer en erreur ou en attente.  

Cette architecture te laisse aussi une place nette pour un provider local plus tard, sans réécrire toute la chaîne.[[1]](https://ocrmypdf.readthedocs.io/en/latest/advanced.html)[[2]](https://docs.mistral.ai/studio-api/batch-processing)[[10]](https://mistral.ai/news/ocr-4/)

## Ce que je changerais dans la spec

J’ajouterais trois décisions explicites :  
- **Sortie primaire** : Markdown, Asciidoc optionnel.[[0]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)
- **Préflight obligatoire** : détection couche texte + score qualité avant OCR.[[6]](https://github.com/ocrmypdf/OCRmyPDF/issues/903)[[1]](https://ocrmypdf.readthedocs.io/en/latest/advanced.html)
- **Provider SPI** : interface provider dès la V1, avec Mistral comme premier backend et possibilité d’en ajouter d’autres.[[2]](https://docs.mistral.ai/studio-api/batch-processing)[[10]](https://mistral.ai/news/ocr-4/)

Ma recommandation concrète :  
- V1 : Markdown seulement en sortie officielle, détection de couche texte, provider abstrait mais une seule implémentation Mistral.[[0]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)[[1]](https://ocrmypdf.readthedocs.io/en/latest/advanced.html)
- V1.1 : `--format both` avec export Asciidoc.  
- V2 : stratégie hybride par page et support de providers locaux/on-prem.[[7]](https://community.adobe.com/t5/acrobat-services-api-discussions/ocr-pdfs-that-are-a-mix-of-text-and-images/td-p/12759899)[[10]](https://mistral.ai/news/ocr-4/)

Oui, je peux te faire une **version révisée de la spec** qui intègre ces trois décisions et ajoute les interfaces Go correspondantes.

Oui aux trois, mais avec des nuances importantes : **Asciidoc en option, détection de couche texte oui, abstraction de provider oui**. Pour ton utilitaire, le meilleur design V1 est probablement : sortie canonique en Markdown, export Asciidoc secondaire, préflight PDF pour éviter l’OCR inutile, et une interface provider dès le départ pour ne pas te verrouiller à Mistral.[[0]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)[[1]](https://ocrmypdf.readthedocs.io/en/latest/advanced.html)[[2]](https://docs.mistral.ai/studio-api/batch-processing)

## Asciidoc

C’est raisonnable de prévoir **Asciidoc**, mais pas comme format primaire de l’OCR, parce que Mistral renvoie nativement du Markdown par page via `pages[].markdown` et les tableaux sont déjà pilotables avec `table_format="markdown"`.[[3]](https://docs.mistral.ai/studio-api/document-processing/basic_ocr)[[0]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)
Du coup, le bon compromis est : **format interne canonique = Markdown**, puis un renderer optionnel Markdown → Asciidoc pour les cas où tu veux intégrer le résultat dans une chaîne éditoriale Asciidoctor. Cela limite le couplage au provider et t’évite de “simuler” une sortie Asciidoc directement depuis l’OCR alors que la source structurée disponible est du Markdown.[[4]](https://mistral.ai/fr/news/mistral-ocr-3/)[[0]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

En pratique, j’ajouterais dans la spec :  
- `--format markdown|asciidoc|both`  
- stockage interne du rendu source en Markdown  
- conversion Asciidoc en second passage déterministe  
- avertissement explicite que certains tableaux complexes ou blocs spéciaux passeront mieux en Markdown qu’en Asciidoc selon la qualité OCR.[[1]](https://ocrmypdf.readthedocs.io/en/latest/advanced.html)[[0]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)

## Couche texte

Oui, il faut **détecter à l’avance** si le PDF contient déjà une couche texte, au moins en mode heuristique, sinon tu vas payer pour OCRer des documents déjà exploitables. Les pratiques d’outils comme OCRmyPDF vont dans ce sens : quand du texte exploitable existe déjà, il est souvent préférable de le sauter ou de ne faire l’OCR que sur les pages réellement scannées.[[5]](https://manpages.debian.org/unstable/ocrmypdf/ocrmypdf.1.en.html)[[6]](https://github.com/ocrmypdf/OCRmyPDF/issues/903)[[1]](https://ocrmypdf.readthedocs.io/en/latest/advanced.html)

Le bon design n’est pas seulement binaire “texte ou OCR”, mais une stratégie à plusieurs modes :  
- `skip-if-text` : si le PDF a une couche texte suffisante, pas d’OCR ;[[6]](https://github.com/ocrmypdf/OCRmyPDF/issues/903)[[1]](https://ocrmypdf.readthedocs.io/en/latest/advanced.html)
- `prefer-text-layer` : extraire le texte natif si la qualité est suffisante, sinon OCR ;  
- `hybrid-per-page` : si possible plus tard, détecter les pages image-only et n’OCRer que celles-là, ce qui est une bonne pratique sur les PDFs mixtes.[[7]](https://community.adobe.com/t5/acrobat-services-api-discussions/ocr-pdfs-that-are-a-mix-of-text-and-images/td-p/12759899)[[8]](https://github.com/ocrmypdf/OCRmyPDF/issues/258)

Pour une V1 Go, je recommanderais un préflight simple :  
- détecter présence de texte extractible avec un parseur PDF ;  
- mesurer une qualité minimale, par exemple nombre de caractères, ratio imprimables, distribution par page ;  
- si le texte est abondant et propre, générer le `.md` depuis la couche texte ; sinon envoyer à l’OCR.  

Autrement dit, il faut distinguer :  
- **présence** d’une couche texte,  
- **qualité** de cette couche texte.  

Un PDF peut contenir une couche texte techniquement présente mais inutilisable, par exemple issue d’un ancien OCR bruité. Dans ce cas, la simple détection “has text” ne suffit pas.[[9]](https://github.com/paperless-ngx/paperless-ngx/issues/4724)[[6]](https://github.com/ocrmypdf/OCRmyPDF/issues/903)

## Abstraction provider

Oui, je te conseille fortement de **modulariser le provider dès maintenant**. Ton cas d’usage est typique d’un composant qui peut évoluer entre Mistral cloud, un autre fournisseur SaaS, ou un moteur local/on-prem. Mistral lui-même met en avant des variantes self-hosted pour OCR 4, ce qui renforce l’intérêt d’une architecture non verrouillée.[[2]](https://docs.mistral.ai/studio-api/batch-processing)[[10]](https://mistral.ai/news/ocr-4/)

Le point important est de ne pas abstraire “trop haut” ni “trop tôt”. Il faut une interface centrée sur ton domaine, pas sur tous les détails API des vendors. Par exemple :  

```go
type DocumentProvider interface {
    Name() string
    SupportsBatch() bool
    SubmitBatch(ctx context.Context, docs []DocumentJob, opts OCRRequestOptions) (BatchHandle, error)
    PollBatch(ctx context.Context, handle BatchHandle) (BatchStatus, error)
    FetchBatchResults(ctx context.Context, handle BatchHandle) ([]OCRResult, error)
    ProcessOne(ctx context.Context, doc DocumentJob, opts OCRRequestOptions) (OCRResult, error)
}
```

Et surtout un modèle de sortie **normalisé** côté application :  

```go
type OCRResult struct {
    DocumentID string
    Pages      []PageResult
    Metadata   ResultMetadata
    Warnings   []string
}

type PageResult struct {
    PageNumber int
    Markdown   string
    Confidence *float64
}
```

Comme ça, ton renderer Markdown/Asciidoc ne dépend pas directement de Mistral. Cette séparation est utile si tu veux plus tard brancher un provider local, ou comparer coût/qualité entre plusieurs OCR.[[10]](https://mistral.ai/news/ocr-4/)[[1]](https://ocrmypdf.readthedocs.io/en/latest/advanced.html)

## Recommandation d’architecture

Je mettrais ces couches dans la spec :  
- `source/preflight` : détection PDF, texte extractible, qualité, nombre de pages ;  
- `extractor/textlayer` : extraction texte natif ;  
- `provider/ocr` : Mistral et autres providers ;  
- `renderer/markdown` : rendu canonique ;  
- `renderer/asciidoc` : export secondaire ;  
- `policy/decision` : logique “texte natif vs OCR vs skip”.  

La décision par document pourrait ressembler à :  
1. préflight PDF ;  
2. si texte natif de bonne qualité, utiliser texte natif ;  
3. sinon si provider OCR activé, envoyer à l’OCR ;  
4. sinon marquer en erreur ou en attente.  

Cette architecture te laisse aussi une place nette pour un provider local plus tard, sans réécrire toute la chaîne.[[1]](https://ocrmypdf.readthedocs.io/en/latest/advanced.html)[[2]](https://docs.mistral.ai/studio-api/batch-processing)[[10]](https://mistral.ai/news/ocr-4/)

## Ce que je changerais dans la spec

J’ajouterais trois décisions explicites :  
- **Sortie primaire** : Markdown, Asciidoc optionnel.[[0]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)
- **Préflight obligatoire** : détection couche texte + score qualité avant OCR.[[6]](https://github.com/ocrmypdf/OCRmyPDF/issues/903)[[1]](https://ocrmypdf.readthedocs.io/en/latest/advanced.html)
- **Provider SPI** : interface provider dès la V1, avec Mistral comme premier backend et possibilité d’en ajouter d’autres.[[2]](https://docs.mistral.ai/studio-api/batch-processing)[[10]](https://mistral.ai/news/ocr-4/)

Ma recommandation concrète :  
- V1 : Markdown seulement en sortie officielle, détection de couche texte, provider abstrait mais une seule implémentation Mistral.[[0]](https://corsen.ai/fr/formations/mistral-ai/document-ai-ocr/4/)[[1]](https://ocrmypdf.readthedocs.io/en/latest/advanced.html)
- V1.1 : `--format both` avec export Asciidoc.  
- V2 : stratégie hybride par page et support de providers locaux/on-prem.[[7]](https://community.adobe.com/t5/acrobat-services-api-discussions/ocr-pdfs-that-are-a-mix-of-text-and-images/td-p/12759899)[[10]](https://mistral.ai/news/ocr-4/)

Oui, je peux te faire une **version révisée de la spec** qui intègre ces trois décisions et ajoute les interfaces Go correspondantes.