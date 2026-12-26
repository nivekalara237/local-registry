---
title: Interface web
description: Faire tourner le registre avec son interface web sur un second port, ou l'API seule, et permettre à une interface déployée ailleurs de lire l'API.
sidebar_label: Interface web
---

Dans le navigateur, vous pouvez chercher un produit, ouvrir une version et lire ses notes. Vous pouvez aussi télécharger ses fichiers.

Pour publier une version, utilisez `localrectl` ou l’API.

## Deux builds du serveur

| Build | Binaire et image | Ce qui tourne |
| --- | --- | --- |
| **Avec l'interface** (`-ui`) | `local-registry-ui_<version>_<os>_<arch>`, image `local-registry:<version>-ui` | L'API sur le port `8077` et l'interface sur le port `3000`, depuis un seul binaire. |
| **Serveur seul** | `local-registry_<version>_<os>_<arch>`, image `local-registry:<version>` | L'API seule. Déployez une interface ailleurs si vous en avez besoin, par exemple une interface pour plusieurs serveurs. |

Choisissez le binaire `-ui` si vous voulez démarrer l’interface avec le serveur. Elle est déjà intégrée au programme.

Le binaire serveur seul fournit l’API. Les deux utilisent les mêmes réglages.

Au démarrage, le serveur indique dans quel mode il tourne, et pourquoi :

```
INFO web interface on url=http://localhost:3000 api=http://localhost:8077 cors=[http://localhost:3000]
INFO web interface off: API only reason="this binary holds no web interface" cors=[]
```

Pour connaître le mode utilisé, lancez `local-registry config`. La dernière ligne indique `with-ui` ou `server-only`.

Un binaire serveur seul n'échoue jamais à cause des réglages de l'interface : il les ignore et sert l'API.

## Lancer le build avec l'interface

```sh
local-registry serve --asset-path /srv/registry   # de l'archive local-registry-ui
# API :       http://localhost:8077
# Interface : http://localhost:3000
```

```sh
docker run -d -p 8077:8077 -p 3000:3000 -v registry-data:/data \
  ghcr.io/nivekalara237/local-registry:<version>-ui
```

Pour le navigateur, l'interface et l'API sont deux origines (deux ports) : l'interface lit l'API depuis une autre origine. Le serveur l'autorise par défaut pour sa propre interface (voir [CORS](#cors)).

## Réglages

Les réglages de l'interface ne se lisent que dans le [fichier de configuration](../reference/cli.md#fichier-de-configuration), sous `ui`. Seule la désactivation a une option.

```yaml
ui:
  enable: true                            # défaut true
  host: 0.0.0.0                           # défaut : address
  port: 3000                              # défaut 3000
  base-path: /                            # défaut / : le VITE_BASE_PATH du build
  public-url: https://ui.corp.example     # adresse de l'interface dans le navigateur
  api-url: https://registry.corp.example  # adresse de l'API donnée à l'interface
cors:
  allowed-origins:                        # origines de navigateur autorisées à lire l'API
    - https://ui.corp.example
```

| Réglage | Défaut | Description |
| --- | --- | --- |
| `--disable-ui` (`LOCAL_REGISTRY_DISABLE_UI`) | `false` | `true` : le binaire `-ui` ne sert que l'API. L'emporte sur `ui.enable`. |
| `ui.enable` | `true` | `false` : comme `--disable-ui`, depuis le fichier. |
| `ui.host` | `address` | Adresse d'écoute de l'interface. |
| `ui.port` | `3000` | Port de l'interface, de 1 à 65535, différent de `port`. |
| `ui.base-path` | `/` | Chemin sous lequel l'interface est servie, comme `/registry`. Ce doit être le chemin de base avec lequel l'interface a été construite (`VITE_BASE_PATH`). Voir [Chemin de base](#chemin-de-base). |
| `ui.public-url` | `http://localhost:<ui.port>` (`https` avec TLS) | Origine de l'interface dans le navigateur, comme `https://ui.corp.example`. L'API l'autorise par défaut. Réglez-la dès que l'on accède à l'interface par une autre adresse que `localhost`. |
| `ui.api-url` | `public-url`, sinon `http://localhost:<port>` | Adresse de l'API appelée par l'interface, qui la reçoit sur `/config.json`. Un chemin est accepté, comme `https://corp.example/registry`. |
| `cors.allowed-origins` | le `ui.public-url` de l'interface quand elle tourne, sinon aucune | Origines de navigateur autorisées à lire l'API. Voir [CORS](#cors). |

Avec TLS (`tls-cert`, `tls-key`), l'interface parle aussi HTTPS, avec le même certificat.

## Chemin de base

Par défaut, l'interface est servie à la racine de son port : `http://localhost:3000/`. `ui.base-path` la sert sous un chemin, comme `http://localhost:3000/registry/`. C'est utile derrière un reverse proxy qui publie l'interface sous un chemin d'un site existant, comme `https://tools.corp.example/registry/`.

**Le chemin de base se décide à la construction de l'interface.** Sa page charge ses scripts et ses styles depuis le chemin de base avec lequel elle a été construite : la variable `VITE_BASE_PATH` du build de localreui. `ui.base-path` doit avoir la même valeur :

| L'interface a été construite avec | Réglez |
| --- | --- |
| aucun `VITE_BASE_PATH`, ou `/` (les releases officielles) | rien : `ui.base-path` reste `/` |
| `VITE_BASE_PATH=registry` | `ui.base-path: /registry` |
| `VITE_BASE_PATH=tools/registry` | `ui.base-path: /tools/registry` |

`registry`, `/registry` et `/registry/` sont la même valeur. Un chemin de base est fait de segments de lettres, chiffres, `.`, `_`, `~` et `-`, séparés par `/` ; `.` et `..` sont refusés.

Avec un chemin de base :

| Requête | Réponse |
| --- | --- |
| `/registry/…` | L'interface, comme à la racine sans chemin de base. |
| `/registry` et `/` | Une redirection (`301`) vers `/registry/`. |
| tout autre chemin | `404`. |
| `/healthz` et `/config.json` | Servis à la racine **et** sous le chemin de base : les sondes et l'interface les trouvent aux deux endroits. |

**Si les deux ne correspondent pas**, le navigateur demande des fichiers là où le serveur n'en a pas, reçoit la page à leur place et la refuse : la page reste blanche, et la console du navigateur affiche des erreurs comme `Refused to apply style … because its MIME type ('text/html') is not a supported stylesheet MIME type`. Le serveur le détecte au démarrage et écrit un avertissement qui liste les fichiers introuvables :

```
WARN the web interface was built for another base path than ui.base-path: set ui.base-path to the VITE_BASE_PATH of its build ui.base-path=/ "not found"="[/ui/assets/index-Dt7kVvAb.css /ui/theme.js]"
```

Ici, l'interface a été construite avec `VITE_BASE_PATH=ui` : réglez `ui.base-path: /ui`, ou utilisez une interface construite pour la racine.

`ui.public-url` reste une origine, sans le chemin de base : c'est ce que l'API autorise pour CORS. Le log de démarrage affiche l'adresse complète de l'interface, chemin de base compris.

**Derrière un reverse proxy.** Indiquez les adresses que voit le navigateur :

```yaml
public-url: https://registry.corp.example
ui:
  public-url: https://ui.corp.example
  api-url: https://registry.corp.example
```

## CORS

Une page ne peut lire une API d'une autre origine que si l'API l'autorise. Le serveur envoie les en-têtes CORS aux origines de `cors.allowed-origins` :

- **Build `-ui`, sans `cors.allowed-origins` :** l'API autorise sa propre interface, `ui.public-url`.
- **Serveur seul, sans `cors.allowed-origins` :** aucune origine n'est autorisée.
- **Avec `cors.allowed-origins` :** exactement ces origines. Ajoutez l'origine de l'interface elle-même à la liste si elle doit continuer à fonctionner. `allowed-origins: []` n'en autorise aucune.

Sans sessions de connexion, seules les lectures sont autorisées depuis un navigateur : `GET` et `HEAD`, sans cookies. Une page peut envoyer un en-tête `Authorization`, pour lire un serveur lancé avec `--anonymous-read=false` ou appeler `/whoami`, et lire `WWW-Authenticate` sur un `401`. Les routes d'upload et de publication ne reçoivent jamais les en-têtes CORS : une page web ne peut donc pas publier, même avec un token. Avec les [sessions de connexion](./security.md#sessions-de-connexion), ces origines peuvent aussi se connecter, envoyer le cookie de session, écrire avec lui et son jeton anti-CSRF (consultez [Écritures avec le cookie](./security.md#écritures-avec-le-cookie)), et envoyer la [déconnexion chez le fournisseur](./authentication.md#se-déconnecter-chez-le-fournisseur). `*` est refusé : chaque origine est écrite en entier, comme `https://ui.corp.example`, sans chemin.

**Une interface déployée ailleurs**, pour un build serveur seul :

```yaml
cors:
  allowed-origins:
    - https://ui.corp.example
```

## Ce que répond le serveur de l'interface

| Chemin | Réponse |
| --- | --- |
| `/healthz` | `{"status":"ok"}` : sonde de vie de l'interface. |
| `/config.json` | `{"apiUrl": "<ui.api-url>"}` : où l'interface trouve l'API. |
| `/assets/<fichier>` | Un fichier de l'interface, mis en cache un an : son nom change avec son contenu. Un fichier absent répond `404`. |
| tout autre chemin | La page de l'interface, qui affiche le bon écran pour le chemin. |

Avec un chemin de base, tous les chemins sauf `/healthz` et `/config.json` sont placés sous lui, comme `/registry/assets/<fichier>`. Voir [Chemin de base](#chemin-de-base).

Seuls `GET` et `HEAD` sont autorisés. Chaque réponse porte une `Content-Security-Policy` qui n'autorise que les fichiers de l'interface, et les requêtes et formulaires vers `ui.api-url` (la [déconnexion chez le fournisseur](./authentication.md#se-déconnecter-chez-le-fournisseur) est un formulaire posté à l'API).

## Sondes

Chaque serveur a son propre `/healthz` : `http://<hôte>:8077/healthz` pour l'API et `http://<hôte>:3000/healthz` pour l'interface. Si l'un des deux serveurs tombe, l'autre s'arrête aussi, et le processus se termine avec le code `1`.

L'image `local-registry:<version>-ui` vérifie les deux. Si vous changez `ui.port`, ou si vous coupez l'interface avec `ui.enable: false`, donnez au conteneur son propre contrôle de santé. `LOCAL_REGISTRY_DISABLE_UI=true` est pris en compte.

## Voir aussi

- [Configuration](../reference/cli.md)
- [Sécurité](./security.md)
- [Installation](./install.md)
