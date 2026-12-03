---
title: Bibliothèque Go
description: Embarquer Local Registry dans un programme Go, ou lire directement son stockage, avec l'API exportée du paquet racine.
sidebar_label: Bibliothèque Go
---

Le paquet racine du module, `github.com/nivekalara237/local-registry` (nom de paquet `local_registry`), est le serveur qu'exécute le binaire `local-registry`, sous forme de bibliothèque. Utilisez-le pour embarquer le registre dans un autre programme Go, pour ajouter vos propres routes, ou pour lire l'arborescence de stockage (dernière version, `release.json`, index) sans passer par HTTP. Tout ce qui est sous `internal/` est privé.

```sh
go get github.com/nivekalara237/local-registry
```

## Embarquer le serveur

```go
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	localregistry "github.com/nivekalara237/local-registry"
)

func main() {
	const publicURL = "https://registry.corp.example"

	s := localregistry.NewLocalRegistryServer(8077, "0.0.0.0", "/srv/registry")
	if err := s.SetTLS("/etc/local-registry/fullchain.pem", "/etc/local-registry/privkey.pem"); err != nil { // facultatif
		log.Fatal(err)
	}

	audit, err := localregistry.OpenAuditLog("/var/log/local-registry/audit.log")
	if err != nil {
		log.Fatal(err)
	}
	defer audit.Close()
	s.SetAuditLog(audit)

	s.AddUploadRoutes(localregistry.UploadConfig{
		Token:          os.Getenv("LOCAL_REGISTRY_UPLOAD_TOKEN"), // vide : dépôt désactivé (403)
		MaxVersionSize: 4 << 30,                                  // 0 : défaut ; < 0 : pas de limite
		StagingTTL:     48 * time.Hour,
		PublicURL:      publicURL,
	})
	s.AddReleaseRoutes(publicURL)
	s.AddProductRoutes()
	s.AddFileRoute("/assets/binary/{filePath}", "GET", "filePath")
	s.AddRoute("/healthz", "GET", func(context.Context, ...string) any { return map[string]string{"status": "ok"} })

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := s.ServeContext(ctx); err != nil { // nil après un arrêt propre
		log.Fatal(err)
	}
}
```

Un nouveau serveur n'a **aucune route** : enregistrez les groupes dont vous avez besoin. Le binaire les enregistre tous, plus `GET /{product}/artifacts`, `GET /{product}/artifacts/{version}` et `GET /artifacts/all`.

## Serveur

| Fonction ou méthode | Effet |
| --- | --- |
| `NewLocalRegistryServer(port int, addr, assetPath string) *LocalRegistryServer` | Un serveur sans route, qui sert l'arborescence sous `assetPath` (absolu). |
| `NewLocalRegistryServerWith(port int, addr string, l Layout) *LocalRegistryServer` | Idem, sur le layout `l` et ses backends. Consultez [Backends de stockage](#backends-de-stockage). |
| `Layout() Layout` | Le layout que lisent et écrivent les routes. |
| `SetTLS(certFile, keyFile string) error` | HTTPS uniquement, TLS 1.2 ou plus. La paire est chargée immédiatement : un mauvais fichier échoue ici. |
| `TLSEnabled() bool` | Si `SetTLS` a réussi. |
| `SetAuditLog(a *AuditLog)` | Envoie les événements d'audit à `a`. Sans lui, ils vont à `slog` (message `audit`). |
| `AddUploadRoutes(cfg UploadConfig)` | `PUT …/files/{name}`, `POST …/publish`, `GET …/files/{name}`. Consultez [API de dépôt](./api/upload.md). |
| `AddReleaseRoutes(publicURL string)` | `POST /releases/{product}/{version}`, `POST /releases/{version}`, `GET /artifacts/metadatas/{product}`. |
| `AddProductRoutes()` | `GET /products`, `GET /products/search`, `GET /{product}/index`, `GET /{product}/releases/{version}`. |
| `AddFileRoute(uri, method, varName string)` | Sert le fichier public nommé par la variable de chemin `varName`, comme `/assets/binary`. |
| `AddRoute(uri, method string, f func(ctx context.Context, vars ...string) any)` | Une route JSON ; `f` reçoit le contexte de la requête, puis les variables de chemin dans l'ordre où elles apparaissent dans `uri`. |
| `AddRouteE(uri, method string, f func(ctx context.Context, vars ...string) (any, error))` | Idem, avec erreurs : un `*HTTPError` répond son statut et son message ; `ErrNotFound` ou `fs.ErrNotExist` répond `404` ; toute autre erreur répond `500 internal error` et n'est que journalisée. |
| `ServeContext(ctx context.Context) error` | Réserve l'adresse (un port occupé échoue aussitôt), sert jusqu'à la fin de `ctx`, puis laisse jusqu'à 10 s aux requêtes en cours. Exécute la purge du staging. `nil` après un arrêt propre. |
| `Serve()` | `ServeContext` jusqu'à `SIGINT`/`SIGTERM` ; termine le processus avec le code `1` en cas d'erreur. |
| `Handler() http.Handler` | Les routes enregistrées jusque-là, sans journal des requêtes ni délais : pour `httptest`. |

## UploadConfig

| Champ | Type | Signification |
| --- | --- | --- |
| `Token` | `string` | Jeton bearer. Vide : dépôt désactivé, les routes répondent `403`. |
| `MaxFileSize` | `int64` | Plus gros fichier, en octets. `0` ou moins : `DefaultMaxFileSize`. |
| `MaxVersionSize` | `int64` | Octets en staging par version. `0` : défaut ; négatif : pas de limite. |
| `MaxVersionFiles` | `int` | Fichiers en staging par version. `0` : défaut ; négatif : pas de limite. |
| `MaxStagingSize` | `int64` | Octets en staging pour toutes les versions. `0` : défaut ; négatif : pas de limite. |
| `MinFreeSpace` | `int64` | Espace disque qu'un dépôt doit laisser libre. `0` : défaut ; négatif : pas de contrôle. |
| `StagingTTL` | `time.Duration` | Purge les versions en staging inactives depuis cette durée. `0` : défaut ; négatif : jamais. |
| `PublicURL` | `string` | Adresse par laquelle les clients joignent le serveur ; rend absolues les URL de téléchargement écrites. |

| Constante | Valeur |
| --- | --- |
| `DefaultMaxFileSize` | 200 Mio |
| `DefaultMaxVersionSize` | 2 Gio |
| `DefaultMaxVersionFiles` | 100 |
| `DefaultMaxStagingSize` | 10 Gio |
| `DefaultMinFreeSpace` | 1 Gio |
| `DefaultStagingTTL` | 24 h |
| `DefaultCacheTTL` | 5 min |
| `APIVersion` | `"local-registry/v1"` |

## Lire le stockage

Ces fonctions lisent l'arborescence directement, comme le font les routes.

| Fonction | Renvoie |
| --- | --- |
| `NewLayout(assetPath string) Layout` | L'arborescence sous `assetPath`, stockée sur le disque. Chemins locaux : `Root`, `AssetsDir`, `BinariesDir`, `ProductDir`, `VersionDir`, `ArtifactsFile`, `StagingDir`, `UploadsDir`, `UploadTmpDir`. Clés dans les backends : `AssetsKey`, `BinariesKey`, `ProductKey`, `VersionKey`, `ArtifactsKey`, `StagingKey`, `UploadsKey`. Les méthodes de chemin et de clé refusent les noms invalides avec une erreur qui enveloppe `ErrNotFound`. |
| `LatestVersion(l Layout, product string) (string, error)` | La version que désigne `<product>/release.json` ; `ErrNotFound` s'il n'y en a pas. |
| `ReadReleaseDocument(ctx context.Context, l Layout, product, version string) ([]byte, error)` | Le `release.json` d'une version, tel que stocké ; `latest` accepté. |
| `BuildIndex(ctx context.Context, l Layout, product string) (*ProductIndex, error)` | L'[index](./index-json.md) du produit, construit depuis le store. |
| `ReadIndex(ctx context.Context, l Layout, product string) (*ProductIndex, error)` | Ce que répond `GET /{product}/index` : `<product>/index.json` tant qu'il correspond au store, sinon `BuildIndex`. N'écrit rien. |
| `ListProducts(ctx context.Context, l Layout) ([]ProductSummary, error)` | Ce que répond `GET /products`. |
| `ListRelease(ctx context.Context, l Layout, product, version, publicURL string) (*Release, error)` | Ce que répond `POST /releases/{product}/{version}`. |
| `ReadMetadata(l Layout, product, version string) (any, error)` | Le `metadata.json` décodé d'une version ; `latest` ou `""` pour la dernière. |
| `(*Asset).FindAssetPaths(dir string)`, `(*Asset).FindAssetContents(dir string)` | Le parcours du catalogue de `GET /artifacts/all` : chemins, ou contenus. |
| `(*Asset).FindAssetPathsIn(ctx, b Backend, prefix string)`, `(*Asset).FindAssetContentsIn(ctx, b Backend, prefix string)` | Le même parcours sur les clés sous `prefix` dans `b` ; les chemins renvoyés sont des clés. |

```go
ctx := context.Background()
l := localregistry.NewLayout("/srv/registry")
v, err := localregistry.LatestVersion(l, "bridge")
if errors.Is(err, localregistry.ErrNotFound) {
	// pas de dernière version
}
raw, err := localregistry.ReadReleaseDocument(ctx, l, "bridge", v)
var doc localregistry.ReleaseDocument
err = json.Unmarshal(raw, &doc)
```

## Backends de stockage

Un `Layout` garde deux backends : le **store** contient les versions publiées, le backend de **staging** contient les fichiers déposés en attente de publication. Le corps des requêtes est toujours écrit d'abord dans `UploadTmpDir`, sur l'asset path, avant d'atteindre le backend de staging.

| Fonction ou méthode | Renvoie |
| --- | --- |
| `NewDiskBackend(root string) Backend` | Un backend qui stocke ses clés comme des fichiers sous `root`, un répertoire existant. Les clés passent par un `os.Root` : ni `..` ni un lien symbolique ne peut mener hors de `root`. |
| `NewLayoutWith(assetPath string, store, staging Backend) Layout` | Un layout sur des backends explicites. `NewLayout(p)` équivaut à `NewLayoutWith(p, d, d)`, avec `d` un backend disque sur `p`. |
| `NewAmazonS3Backend(ctx context.Context, cfg S3Config) (Backend, error)` | Un backend sur un bucket S3 : AWS S3, ou un stockage compatible via `cfg.Endpoint`. Il vérifie que le bucket est joignable et, avec `cfg.CheckWrite`, qu'un objet de test peut être écrit puis supprimé ; `ctx` borne ces vérifications. Les identifiants viennent de la chaîne par défaut du SDK AWS (variables `AWS_*`, profil, rôle IAM). |
| `NewDebugBackend(b Backend, name string) Backend` | `b` avec chacune de ses opérations écrite au niveau debug de `slog`, sous `name` (`disk`, `s3`) : l'opération, ses clés, la taille, la durée et l'erreur. `Rename` est conservé quand `b` l'a. Passez le même backend enveloppé comme store et staging quand ils ne font qu'un. |
| `(Layout).Store() Backend`, `(Layout).Staging() Backend` | Les deux backends d'un layout. |
| `(Layout).WithSignedDownloads(ttl time.Duration) Layout` | Le layout avec ses téléchargements redirigés (`302`) vers des URLs du store signées pour `ttl`, entre `MinSignedURLTTL` (1 min) et `MaxSignedURLTTL` (7 jours), au lieu d'être transmis. Sans effet sur un store qui ne sait pas signer (le disque). `S3Config.PublicEndpoint` fixe l'endpoint écrit dans les URLs. |
| `(Layout).WithReadCache(ttl time.Duration) Layout` | Le layout avec les lectures d'un stockage objet (liste des produits, index) mises en cache pendant `ttl` ; `0` : pas de cache. `NewLayoutWith` met en cache pendant `DefaultCacheTTL` (5 min). Sans effet sur le disque, lu à chaque requête. |

Champs de `S3Config` : `Bucket` ; `Prefix`, ajouté devant chaque clé ; `Region` ; `Endpoint`, vide pour AWS ; `PathStyle`, `true` pour MinIO et certains stockages compatibles ; `CheckWrite` ; `PublicEndpoint`, l'endpoint écrit dans les URLs signées, vide pour `Endpoint`.

Une version est publiée en renommant son répertoire de staging quand le store et le staging sont le même backend disque. Sinon ses fichiers sont copiés (côté serveur dans un même bucket), et `release.json` est écrit en dernier : une version sans lui n'est jamais visible.

```go
l := localregistry.NewLayoutWith("/srv/registry",
	localregistry.NewDiskBackend("/mnt/published"), // versions publiées
	localregistry.NewDiskBackend("/srv/registry"),  // staging
)
s := localregistry.NewLocalRegistryServerWith(8077, "0.0.0.0", l)
```

## Types et utilitaires

| Nom | Signification |
| --- | --- |
| `Backend`, `S3Config` | L'endroit où un `Layout` stocke ses fichiers, et les réglages d'un backend S3. Consultez [Backends de stockage](#backends-de-stockage). |
| `ReleaseDocument`, `ReleaseArtifact`, `ReleaseChecksums`, `Change` | [release.json](./release-json.md). |
| `ProductIndex`, `IndexVersion`, `ProductSummary` | [index.json](./index-json.md) et `GET /products`. |
| `ProductFile`, `Owner`, `Link` | [registry.yaml](./registry-yaml.md). |
| `Release`, `ReleaseAsset` | La réponse de `POST /releases/{product}/{version}`. |
| `Asset`, `AssetPath`, `AssetContents` | Le catalogue de `GET /artifacts/all`. |
| `HTTPError` | Une erreur dont le statut et le message sont envoyés tels quels au client. |
| `AuditLog`, `OpenAuditLog(path string) (*AuditLog, error)` | Le journal d'audit : en ajout, fichier en mode `0600`, répertoire créé si besoin. |
| `ErrNotFound` | Fait répondre `404` à un gestionnaire `AddRouteE`. |
| `ValidName(s string) bool` | La règle de nommage de toutes les variables de chemin. |
| `IsPublicFile(name string) bool` | La règle des routes de fichiers : un chemin propre dans `bin.local/assets/` ou `assets/`, sans segment commençant par `.`. |
| `TokenID(token string) string` | Le `token_id` d'un jeton : les 12 premiers chiffres hexadécimaux de son sha256. |
