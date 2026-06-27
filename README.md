# pdf2md

Convertit des PDF en Markdown via OCR (Mistral). Deux modes au-dessus d'un même moteur.

## Installation

    go build -o pdf2md ./cmd/pdf2md

## Configuration

Copier `.env.example` en `.env` et renseigner la clé :

    MISTRAL_API_KEY=...
    # MISTRAL_BASE_URL=https://api.mistral.ai   # optionnel (self-host OCR 4)

L'environnement réel l'emporte sur le `.env`. Le `.env` est gitignoré.

## Usage

Un fichier (écrit `livre.md` à côté ; `-o -` pour stdout) :

    ./pdf2md livre.pdf

Un répertoire récursif, en batch, écrit un `.md` à côté de chaque PDF :

    ./pdf2md scan ./corpus

Reprendre un batch interrompu :

    ./pdf2md resume ./corpus

Sont sautés les PDF dont le `.md` voisin existe, est non vide, et n'est pas plus
ancien que le PDF. `--force` retraite tout.

## Codes de sortie

- `0` succès complet ou tout sauté
- `1` erreur fatale
- `2` succès partiel (au moins un document en erreur)
