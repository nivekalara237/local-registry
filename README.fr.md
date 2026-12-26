<p align="center">
  <img alt="local-registry" src="./assets/logo-fl.svg?v=3&s=300" height="300" />
</p>

<p align="center">
  <a href="https://github.com/nivekalara237/local-registry/actions/workflows/ci.yml"><img alt="ci" src="https://github.com/nivekalara237/local-registry/actions/workflows/ci.yml/badge.svg" /></a>
  <a href="https://github.com/nivekalara237/local-registry/actions/workflows/tests.yml"><img alt="tests" src="https://github.com/nivekalara237/local-registry/actions/workflows/tests.yml/badge.svg" /></a>
  <a href="https://github.com/nivekalara237/local-registry/actions/workflows/security.yml"><img alt="security" src="https://github.com/nivekalara237/local-registry/actions/workflows/security.yml/badge.svg" /></a>
  <a href="https://github.com/nivekalara237/local-registry/actions/workflows/e2e.yml"><img alt="e2e" src="https://github.com/nivekalara237/local-registry/actions/workflows/e2e.yml/badge.svg" /></a>
  <a href="https://codecov.io/gh/nivekalara237/local-registry">
    <img alt="coverage" src="https://codecov.io/gh/nivekalara237/local-registry/graph/badge.svg?token=3UEZCSODUL" />
  </a>
  <a href="https://github.com/nivekalara237/local-registry/actions/workflows/release.yml"><img alt="release" src="https://github.com/nivekalara237/local-registry/actions/workflows/release.yml/badge.svg" /></a>
</p>
<p align="center">
    <a href="https://github.com/nivekalara237/local-registry/releases"><img alt="dernière version" src="https://img.shields.io/github/v/release/nivekalara237/local-registry?include_prereleases&sort=semver&display_name=tag&label=version" /></a>
    <a href="https://github.com/nivekalara237/local-registry/actions/workflows/docs.yml"><img alt="docs" src="https://github.com/nivekalara237/local-registry/actions/workflows/docs.yml/badge.svg" /></a>
    <a href="LICENSE"><img alt="licence" src="https://img.shields.io/badge/license-Apache--2.0-blue.svg" /></a>
</p>

<p align="center"><a href="https://docs.localregistry.dev/fr/"><b>Documentation</b></a> | <a href="README.md">English</a></p>

# local-registry

**Un registre privé de versions pour vos livrables internes.** Les équipes y publient des fichiers versionnés (binaires Go construits par [goreleaser](https://goreleaser.com), migrations de base de données, paquets de configuration, n'importe quel fichier), et les serveurs, scripts et pipelines les y téléchargent en HTTP simple.

Un binaire statique, aucune base de données : tout tient dans un dossier que l'on sauvegarde comme n'importe quel autre.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./assets/web-interface-fr-dark.png" />
    <img alt="Catalogue de l’interface web : les filtres à gauche, un champ de recherche et une fiche par produit" src="./assets/web-interface-fr-light.png" width="900" />
  </picture>
  <br /><sub>L’interface web, incluse dans les versions <code>-ui</code> (données d’exemple).</sub>
</p>

## Pourquoi local-registry

- **Jamais de version à moitié publiée.** Une nouvelle version n'apparaît qu'une fois tous ses fichiers arrivés et vérifiés. Vos serveurs ne téléchargent jamais une version incomplète.
- **Vous recevez exactement ce qui a été construit.** Chaque fichier est contrôlé à son arrivée : un fichier abîmé ou remplacé est refusé.
- **Une version ne change plus.** Une fois publiée, une version reste telle quelle : ce que vous avez installé hier est ce que vous installez aujourd'hui.
- **Simple pour les scripts et les outils.** Chaque produit et chaque version sont décrits dans le même format simple : trouver « la dernière version » ou « le build Linux » tient en une requête. Voir le [standard `local-registry/v1`](SPEC.fr.md).
- **Fonctionne avec vos outils.** Publiez la sortie de [goreleaser](https://goreleaser.com) telle quelle, ou n'importe quel dossier de fichiers.
- **Simple à faire tourner.** Un seul programme, pas de base de données, les fichiers sur un disque ou dans un bucket. Chaque action est journalisée.
- **Qui êtes-vous, et que pouvez-vous faire ?** Publier demande des identifiants : un token d'upload, des utilisateurs avec un mot de passe (Basic), ou les tokens et les connexions de votre fournisseur d'identité (OAuth2, OIDC). Avec Basic et OAuth2/OIDC, l'accès est fondé sur les rôles (RBAC) : chaque utilisateur ou rôle reçoit ses permissions, comme lire ou publier. Voir [Authentification](#authentification).

## Démarrage rapide

Lancez le serveur :

```sh
export LOCAL_REGISTRY_UPLOAD_TOKEN="$(openssl rand -hex 32)"
docker run -d --name local-registry -p 8077:8077 \
  -v local-registry-data:/data -e LOCAL_REGISTRY_UPLOAD_TOKEN \
  nivekalara237/local-registry:latest
```

Publiez une version avec [localrectl](https://github.com/nivekalara237/localrectl/releases), l'outil de publication : une fiche produit et des fichiers.

```sh
mkdir -p out && echo "hello" > out/hello.txt
printf 'apiVersion: local-registry/v1\ndisplayName: Hello\n' > registry.yaml

export LOCAL_REGISTRY_URL=http://localhost:8077
localrectl publish hello --root out --version v1.0.0 --no-semver-standard \
  --product-file registry.yaml --latest
```

Consommez-la :

```sh
curl -s http://localhost:8077/hello/releases/latest    
curl -sO http://localhost:8077/hello/artifacts/v1.0.0/files/hello.txt
```

Avec goreleaser, lancez `goreleaser release`, puis `localrectl publish <produit> --goreleaser-dir dist --product-file registry.yaml --latest`.

## Documentation

La documentation complète, en français et en anglais, se trouve dans [`website/`](website/README.md). C'est un site Docusaurus, et chaque page se lit aussi sur GitHub.

| Je veux…                             | Lire                                                                                                                                                                                                                                                                                         |
|--------------------------------------|----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| Comprendre le modèle                 | [Introduction](website/i18n/fr/docusaurus-plugin-content-docs/current/intro.md), [Staging et publication](website/i18n/fr/docusaurus-plugin-content-docs/current/concepts/staging-and-publish.md)                                                                                            |
| Essayer en 5 minutes                 | [Démarrage rapide](website/i18n/fr/docusaurus-plugin-content-docs/current/getting-started/quick-start.md)                                                                                                                                                                                    |
| Publier depuis goreleaser ou une CI  | [Publier avec goreleaser](website/i18n/fr/docusaurus-plugin-content-docs/current/guides/publish-with-goreleaser.md), [Pipelines CI](website/i18n/fr/docusaurus-plugin-content-docs/current/guides/ci-pipelines.md)                                                                           |
| Publier des fichiers sans goreleaser | [Publier des fichiers simples](website/i18n/fr/docusaurus-plugin-content-docs/current/guides/publish-plain-files.md)                                                                                                                                                                         |
| Publier de gros fichiers (modèles d'IA, images disque) | [Publier de gros fichiers](website/i18n/fr/docusaurus-plugin-content-docs/current/guides/publish-large-files.md) |
| Installer et exploiter le serveur    | [Installation](website/i18n/fr/docusaurus-plugin-content-docs/current/operations/install.md), [Configuration](website/i18n/fr/docusaurus-plugin-content-docs/current/operations/configuration.md), [Sécurité](website/i18n/fr/docusaurus-plugin-content-docs/current/operations/security.md) |
| Intégrer l'API                       | [Consommer les versions](website/i18n/fr/docusaurus-plugin-content-docs/current/guides/consume-releases.md), [Référence de l'API HTTP](website/i18n/fr/docusaurus-plugin-content-docs/current/reference/api/index.md)                                                                        |
| Résoudre un problème                 | [Dépannage](website/i18n/fr/docusaurus-plugin-content-docs/current/troubleshooting.md)                                                                                                                                                                                                       |

Le [standard `local-registry/v1`](SPEC.fr.md) est la définition normative de `registry.yaml`, `release.json`, `index.json` et des règles de publication, pour ceux qui écrivent des clients ou des outils.

## Installation

### Script d'installation (dernière version)

Linux et macOS :

```sh
curl -fsSL https://get.localregistry.dev | bash -s -- --ui
```

Windows (PowerShell, sans droits administrateur) :

```powershell
$env:LOCAL_REGISTRY_UI = "true"
irm https://getw.localregistry.dev | iex
```

Le script trouve la dernière release pour votre système, vérifie son sha256, installe `local-registry` (dans `/usr/local/bin`, ou `%LOCALAPPDATA%\Programs\local-registry` sous Windows, ajouté au PATH), puis affiche sa version. Options :

| Linux et macOS | Windows | Effet |
| --- | --- | --- |
| `bash -s -- --version 1.5.2` | `$env:LOCAL_REGISTRY_VERSION = "1.5.2"` | Installer cette version |
| `bash -s -- --ui` | `$env:LOCAL_REGISTRY_UI = "true"` | Installer le build avec l'[interface web](website/i18n/fr/docusaurus-plugin-content-docs/current/operations/web-interface.md) |
| `bash -s -- --dir "$HOME/.local/bin"` | `$env:LOCAL_REGISTRY_INSTALL_DIR = "C:\outils"` | Installer ailleurs (sans `sudo` avec un dossier à vous) |

Par exemple : `curl -fsSL https://get.localregistry.dev | bash -s -- --version 1.5.2 --ui`.

### Binaire (toute version)

Chaque [release GitHub](https://github.com/nivekalara237/local-registry/releases) contient des archives pour Linux, macOS et Windows, en amd64 et arm64 :

```sh
VERSION=1.5.2 OS=linux ARCH=amd64       # OS : linux, darwin ou windows ; ARCH : amd64 ou arm64
BASE=https://github.com/nivekalara237/local-registry/releases/download/v$VERSION

curl -fsSLO "$BASE/local-registry_${VERSION}_${OS}_${ARCH}.tar.gz"
curl -fsSLO "$BASE/local-registry_${VERSION}_checksums.txt"
sha256sum --ignore-missing -c "local-registry_${VERSION}_checksums.txt"   # macOS : shasum -a 256 -c

tar xzf "local-registry_${VERSION}_${OS}_${ARCH}.tar.gz" local-registry
sudo install -m 0755 local-registry /usr/local/bin/local-registry
```

Les archives Windows sont des `.zip`. Pour le build avec l'interface web, remplacez `local-registry_` par `local-registry-ui_` dans le nom de l'archive.

### Docker

Images signées pour `linux/amd64` et `linux/arm64`, sur GitHub Container Registry et Docker Hub :

```sh
docker run -d --name local-registry -p 8077:8077 -v local-registry-data:/data \
  ghcr.io/nivekalara237/local-registry:1.5.2
```

Avec l'interface web sur le port `3000`, utilisez le tag suffixé `-ui` :

```sh
docker run -d --name local-registry -p 8077:8077 -p 3000:3000 -v local-registry-data:/data \
  ghcr.io/nivekalara237/local-registry:1.5.2-ui
```

### Compiler depuis les sources (Go)

Avec Go 1.27 ou plus récent :

```sh
git clone https://github.com/nivekalara237/local-registry.git && cd local-registry
go build -o local-registry ./cmd
```

Pour le build avec l'interface web, récupérez-la d'abord : `scripts/fetch-webapp.sh && go build -tags webapp -o local-registry ./cmd`.

[Installation](website/i18n/fr/docusaurus-plugin-content-docs/current/operations/install.md) couvre systemd, Docker et Kubernetes.

## Stockage

Les versions publiées sont stockées sur un disque ou dans un bucket S3, au choix avec `storage-type`. Tout stockage compatible S3 fonctionne via `storage-s3-endpoint`. Les stockages marqués *Prévu* ne sont pas encore supportés ni testés :

| | Stockage | Supporté | Testé | Résultat |
| :---: | --- | :---: | --- | :---: |
| <img src="assets/storage/disk.svg" alt="" height="28" /> | **Disque** | <img src="assets/storage/check.svg" alt="oui" height="20" /> | CI | <img src="assets/storage/check.svg" alt="oui" height="20" /> |
| <img src="assets/storage/amazon-s3.svg" alt="" height="28" /> | **Amazon S3** | <img src="assets/storage/check.svg" alt="oui" height="20" /> | Manuellement | <img src="assets/storage/check.svg" alt="oui" height="20" /> |
| <img src="assets/storage/seaweedfs.png" alt="" height="28" /> | **SeaweedFS** | <img src="assets/storage/check.svg" alt="oui" height="20" /> | CI et manuellement | <img src="assets/storage/check.svg" alt="oui" height="20" /> |
| <img src="assets/storage/minio.svg" alt="" height="28" /> | **MinIO** | <img src="assets/storage/check.svg" alt="oui" height="20" /> | Manuellement | <img src="assets/storage/check.svg" alt="oui" height="20" /> |
| <img src="assets/storage/rustfs.svg" alt="" height="28" /> | **RustFS** | <img src="assets/storage/check.svg" alt="oui" height="20" /> | Manuellement | <img src="assets/storage/check.svg" alt="oui" height="20" /> |
| <img src="assets/storage/garage.svg" alt="" height="28" /> | **Garage** | <img src="assets/storage/check.svg" alt="oui" height="20" /> | Manuellement | <img src="assets/storage/check.svg" alt="oui" height="20" /> |
| <img src="assets/storage/azure.svg" alt="" height="28" /> | **Azure Blob Storage** | Prévu | | |
| <img src="assets/storage/google-cloud-storage.svg" alt="" height="28" /> | **Google Cloud Storage** | Prévu | | |
| <img src="assets/storage/oracle.svg" alt="" height="28" /> | **Oracle Object Storage** | Prévu | | |
| <img src="assets/storage/alibabacloud.svg" alt="" height="28" /> | **Alibaba Cloud OSS** | Prévu | | |
| <img src="assets/storage/openstack.svg" alt="" height="28" /> | **OpenStack Swift** | Prévu | | |
| <img src="assets/storage/cloudflare.svg" alt="" height="28" /> | **Cloudflare R2** | Prévu | | |
| <img src="assets/storage/backblaze.svg" alt="" height="28" /> | **Backblaze B2** | Prévu | | |
| <img src="assets/storage/wasabi.svg" alt="" height="28" /> | **Wasabi** | Prévu | | |
| <img src="assets/storage/digitalocean.svg" alt="" height="28" /> | **DigitalOcean Spaces** | Prévu | | |
| <img src="assets/storage/ovh.svg" alt="" height="28" /> | **OVHcloud Object Storage** | Prévu | | |
| <img src="assets/storage/scaleway.svg" alt="" height="28" /> | **Scaleway Object Storage** | Prévu | | |
| <img src="assets/storage/hetzner.svg" alt="" height="28" /> | **Hetzner Object Storage** | Prévu | | |

Avec un bucket, les identifiants viennent de la chaîne AWS (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, un profil ou un rôle), et `storage-downloads: redirect` renvoie les clients vers des URL signées au lieu de diffuser les fichiers. Consultez [Stockage et sauvegarde](website/i18n/fr/docusaurus-plugin-content-docs/current/operations/storage-and-backup.md) et [Configuration](website/i18n/fr/docusaurus-plugin-content-docs/current/reference/cli.md).

## Authentification

Le serveur répond à deux questions pour chaque requête : qui êtes-vous (l'authentification), et que pouvez-vous faire (des permissions comme `read` et `publish`). La lecture est publique par défaut ; `--anonymous-read=false` demande des identifiants pour chaque lecture. Les méthodes se combinent : le token d'upload reste disponible pour la CI à côté des utilisateurs de Basic ou du fournisseur d'identité.

| Méthode | Supportée | Qui êtes-vous ? | Que pouvez-vous faire ? (RBAC) | Testée |
| | Méthode | Supportée | Qui êtes-vous ? | Que pouvez-vous faire ? (RBAC) | Testée | Résultat |
| :---: | --- | :---: | --- | --- | --- | :---: |
| <img src="assets/auth/token.svg" alt="" height="28" /> | **Token d'upload** (`Bearer`) | <img src="assets/storage/check.svg" alt="oui" height="20" /> | Une identité partagée, nommée par son `token_id` | Tout : pas de rôles | CI | <img src="assets/storage/check.svg" alt="oui" height="20" /> |
| <img src="assets/auth/basic.svg" alt="" height="28" /> | **Basic** (utilisateur et mot de passe) | <img src="assets/storage/check.svg" alt="oui" height="20" /> | Le nom d'utilisateur | Les `scopes` de chaque utilisateur | CI | <img src="assets/storage/check.svg" alt="oui" height="20" /> |
| <img src="assets/auth/oauth2.svg" alt="" height="28" /> | **OAuth2 / JWT** (`Bearer`) | <img src="assets/storage/check.svg" alt="oui" height="20" /> | Le `sub` du token, par émetteur | Les rôles ou scopes du token, associés à des permissions ; `required-claims` | CI, manuellement (Keycloak, Dex, Casdoor) | <img src="assets/storage/check.svg" alt="oui" height="20" /> |
| <img src="assets/auth/oidc.svg" alt="" height="28" /> | **OIDC** (connexion à l'interface web, déconnexion chez le fournisseur) | <img src="assets/storage/check.svg" alt="oui" height="20" /> | La personne connectée chez le fournisseur | Les rôles de l'ID token, associés à des permissions | CI, manuellement (Keycloak, Dex) | <img src="assets/storage/check.svg" alt="oui" height="20" /> |
| <img src="assets/auth/ldap.svg" alt="" height="28" /> | **LDAP** | Bientôt | | | | |
| <img src="assets/auth/saml.svg" alt="" height="28" /> | **SAML 2.0** | Pas nativement | | | | |

Pour SAML 2.0, placez devant un fournisseur qui le traduit en OIDC, comme Keycloak et son identity brokering. Voir [Authentification](website/i18n/fr/docusaurus-plugin-content-docs/current/operations/authentication.md) et [Sécurité](website/i18n/fr/docusaurus-plugin-content-docs/current/operations/security.md).

## Contribuer

Les issues et pull requests sont les bienvenues. Avant d'ouvrir une pull request :

```sh
gofmt -l . && go vet ./... && go test -race ./...
cd website && npm ci && npm run build    # si vous modifiez la documentation
```

## Licence

Licence Apache 2.0 : voir [LICENSE](LICENSE) et [NOTICE](NOTICE).
