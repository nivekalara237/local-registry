---
title: Supervision
description: Health check, sortie au démarrage, logs de requêtes, codes de sortie et délais du serveur.
---

Pour vérifier que Local Registry répond, appelez `/healthz`.

Pour comprendre ce qui se passe pendant son fonctionnement, consultez les journaux de requêtes. Les codes de sortie indiquent aussi pourquoi le processus s’est arrêté. Cette page explique comment les lire.

## Health check

```sh
curl -fsS http://localhost:8077/healthz
```

```json
{
  "status": "ok"
}
```

`/healthz` répond `200` dès que le serveur accepte des requêtes. Il ne demande pas de token, même avec `--anonymous-read=false`, et ne lit rien sur le disque. `/livez` donne la même réponse, sous le nom qu'utilise Kubernetes. Utilisez-le comme sonde de vie et de disponibilité, comme `HEALTHCHECK` Docker (intégré à l'image), ou comme contrôle du load balancer. L'[interface web](./web-interface.md) a son propre `/healthz` sur son port (`3000`) ; une requête réussie de l'interface (ses fichiers, sa sonde) n'est journalisée qu'au niveau debug.

Une sonde réussie n'écrit pas de ligne de log de requête : une sonde chaque seconde n'inonde pas les logs. Elle apparaît avec `--debug`, et une sonde en échec est toujours loguée.

Il ne vérifie pas le disque. Surveillez l'espace libre à part (voir [Quoi surveiller](#quoi-surveiller)).

## Sortie au démarrage

Au démarrage, le serveur affiche une bannière sur la sortie standard :

```
           ▗▄██▄▖
       ▗▄▟████████▙▄▖
    ▄▄████████████████▄▄
▗▄▟██████████████████████▙▄▖
▄▛▀██████████████████████▀▜▄
███▙▄▀▜██████████████▛▀▄▞▀ ▐
███████▄▞▀████████▀▚▄▀▘    ▐
██████████▙▄▀▜▛▀▄▞▀  ▄▟▄▖  ▐    Local Registry
█████████████▌▐▀ ▗▄█████▀▄ ▐    Self-hosted registry
█████████████▌▐  ▙▄▀█▀▄▟██ ▐
█████████████▌▐  ███▐█████ ▐
█████████████▌▐  ███▐████▛ ▐
▝▀▜██████████▌▐  ▀▜█▐█▀▘▄▖▀▘
    ▝▀███████▌▐     ▗▄▀▘
        ▀▜███▌▐  ▄▞▀
           ▝▀▌▐▀▘

Listen      : http://127.0.0.1:8077
Start At    : 2026-10-18 10:56:12.091998 +0200 CEST m=+0.003639167
Assets Path : /srv/registry
```

Dans un terminal, le logo est en couleurs ; il est en texte simple quand la sortie standard n'est pas un terminal (`docker logs`, un fichier, un pipe), quand `NO_COLOR` est défini, ou quand `TERM` vaut `dumb`.

`Listen` montre le schéma et l'adresse réellement liée : avec `--port 0`, le port choisi par le système.

Les avertissements partent sur la sortie d'erreur, avant la bannière :

| Ligne | Signification |
| --- | --- |
| `LOCAL_REGISTRY_UPLOAD_TOKEN is not set: upload is disabled` | Serveur en lecture seule. Normal pour un miroir, une erreur sinon. |
| `warning: upload is enabled on … without TLS: the token travels in clear text …` | Upload sur une adresse réseau sans TLS dans le serveur. Acceptable derrière un proxy TLS uniquement. |
| `warning: <file> holds the upload token but is readable by other users …` | Faites `chmod 600` sur le fichier de configuration. |
| `WARN upload token generation skipped: a token is already configured …` | `--disable-generate-token=false` avec un token configuré : le token configuré reste utilisé. |

## Logs de requêtes

Le serveur écrit une ligne par requête sur la sortie d'erreur :

```
2026/10/18 10:56:15 INFO request method=PUT path=/billing-api/artifacts/v2.4.0/files/metadata.json status=201 bytes=112 duration=6.7ms remote=10.0.4.12
```

| Champ | Contenu |
| --- | --- |
| `method`, `path` | La requête. La query string n'est pas journalisée. |
| `status` | Le statut HTTP envoyé. |
| `bytes` | Octets du corps de la réponse. |
| `duration` | Durée de traitement de la requête. |
| `remote` | Le pair TCP. |
| `forwarded_for` | `X-Forwarded-For` tel qu'envoyé, s'il est présent. Non vérifié. |

Une requête en échec ajoute une seconde ligne, `WARN` pour un `4xx` et `ERROR` pour un `5xx`, avec la cause exacte. Pour un `500`, cette ligne est le seul endroit où la cause apparaît : le client reçoit `internal error`.

```
2026/10/18 10:58:02 WARN request failed method=PUT path=/billing-api/artifacts/v2.4.0/files/artifacts.json status=422 error="artifacts.json references billing-api_2.4.0_linux_amd64.tar.gz, which is not uploaded: upload every file first, artifacts.json last"
```

Autres lignes possibles :

| Ligne | Signification |
| --- | --- |
| `INFO shutting down` | `SIGINT` ou `SIGTERM` reçu. |
| `ERROR audit log write failed` | Le journal d'audit n'a pas pu être écrit. La requête a quand même réussi. |
| `ERROR staging purge failed` | Une version en staging n'a pas pu être retirée. |

## Sortie de debug

`--debug` (ou `LOCAL_REGISTRY_DEBUG=true`, ou `debug: true` dans le fichier de configuration) ajoute des lignes `DEBUG` sur la sortie d'erreur, entre les logs de requêtes. Elles n'atteignent jamais le journal d'audit, et le jeton de dépôt, l'en-tête `Authorization` et les identifiants AWS ne sont jamais écrits. Sans `--debug`, la sortie ne change pas.

Surtout utile avec un bucket, la sortie de debug montre :

- **Chaque opération de stockage** : son backend (`disk`, `s3`), ses clés, la taille, la durée, et son erreur. Une clé absente donne `missing=true`, pas une erreur. Une copie à l'intérieur d'un bucket écrit une ligne au début et une autre à la fin.
- **Les détails S3** : un `PutObject` ou un upload multipart et ses parties (`part=3/5`, taille, durée), les copies multipart au-delà de 512 Mio, les uploads multipart annulés, et les messages du SDK AWS.
- **Les téléchargements signés** : `download redirected` avec la clé, la taille et la durée ; jamais l'URL signée. Le log de requêtes montre le `302`, avec `bytes=0`.
- **Un fichier haché à nouveau** à la publication, quand le stockage ne connaît pas son SHA-256 (le disque, ou un objet sans sa `x-amz-meta-sha256`) : sa progression, puis `sha256 computed` avec sa taille et sa durée.
- **Les étapes d'upload et de publication** : l'attente du verrou d'upload, le fichier mis en staging, les vérifications, la promotion et sa durée, la purge.
- **La progression de chaque transfert** : le corps de la requête (`client` vers `disk`), son envoi au bucket (`disk` vers `s3`), la publication depuis un staging local, et les téléchargements (`s3` ou `disk` vers `client`). Un fichier de 8 Mio ou plus a une ligne toutes les 5 secondes ; chaque fichier a une dernière ligne avec sa taille, sa durée et son débit, ou l'endroit où il s'est arrêté.

```
DEBUG [client:===================>          :disk]  66%  200.0MiB/300.0MiB  40.0MiB/s  5s  ETA 2s op=upload file=big/1.0.0/big.bin
DEBUG [client:==============================:disk] 100%  300.0MiB in 7s (40.0MiB/s) op=upload file=big/1.0.0/big.bin
DEBUG s3 put key=bin.local/.uploads-parts/WDDV43O37O675HD65P2O2HWEVW size=314572800 method=multipart parts=5 concurrency=4
DEBUG s3 part op=upload key=bin.local/.uploads-parts/WDDV43O37O675HD65P2O2HWEVW part=1/5 size=67108864 duration=592ms
DEBUG [disk:==============================:s3] 100%  300.0MiB in 820ms (365.7MiB/s) op=upload file=big/1.0.0/big.bin
DEBUG upload lock acquired op=upload target=big/1.0.0/big.bin waited=208ns
DEBUG storage backend=s3 op=Copy src=bin.local/.uploads-parts/WDDV43O37O675HD65P2O2HWEVW dst=bin.local/.uploads/big/1.0.0/big.bin duration=219ms
DEBUG [s3:==============>               :client]  50%  152.5MiB/300.0MiB  30.4MiB/s  5s  ETA 5s op=download file=big/1.0.0/big.bin
DEBUG [s3:==============================:client] 100% (from 50%)  150.0MiB in 5s (30.5MiB/s) op=download file=big/1.0.0/big.bin
```

Un téléchargement repris avec `Range` part de son offset : `(from 50%)`. Une ligne de progression compte les octets lus à la source : sur un endpoint en HTTP simple, le SDK lit une partie une fois pour la signer, puis une fois pour l'envoyer, donc la barre peut avoir une partie d'avance sur le réseau.

> [!WARNING]
> La sortie de debug écrit plusieurs lignes par requête. Activez-la pour diagnostiquer, pas en permanence en production.

## Codes de sortie

| Code | Quand |
| --- | --- |
| `0` | Arrêt propre : après `SIGINT` ou `SIGTERM`, toutes les requêtes en cours ont fini en moins de 10 secondes. |
| `1` | Le serveur a échoué : port occupé, adresse indisponible, certificat ou clé TLS invalide, journal d'audit impossible à ouvrir, ou requêtes encore en cours 10 secondes après le signal d'arrêt (`Error: context deadline exceeded`). |
| `2` | Erreur de ligne de commande ou de configuration. Rien n'a démarré. Consultez [Configuration](configuration.md). |

Avec systemd, `Restart=on-failure` redémarre sur `1` et aussi sur `2`. Une erreur de configuration tourne alors en boucle : `journalctl -u local-registry` affiche le message.

## Délais

| Délai | Valeur | Portée |
| --- | --- | --- |
| Lecture des en-têtes de requête | 5 s | Toutes les requêtes. |
| Écriture de la réponse | **20 s** | Toutes les routes sauf upload, publication et téléchargements de fichiers. |
| Inactivité d'un téléchargement | 20 s | Téléchargements de fichiers : le délai entre deux blocs envoyés, pas le téléchargement entier. |
| Lecture et écriture | 30 min | `PUT …/files/{name}` et `POST …/publish`. |
| Connexion keep-alive inactive | 60 s | Toutes les connexions. |
| Arrêt propre | 10 s | Requêtes en cours après `SIGINT` ou `SIGTERM`. |

> [!NOTE]
> Un téléchargement peut durer le temps nécessaire. Il n'est coupé que si aucune donnée n'a pu être envoyée pendant 20 secondes (client ou stockage bloqué). Les clients peuvent alors reprendre avec une requête `Range`, par exemple `curl -C -`.

Laissez à votre superviseur plus de 10 secondes pour arrêter le processus : `TimeoutStopSec=15` pour systemd, `terminationGracePeriodSeconds: 30` pour Kubernetes.

## Quoi surveiller

| Signal | Source | Pourquoi |
| --- | --- | --- |
| `/healthz` en échec | Sonde | Le serveur est arrêté. |
| Espace libre de l'asset path sous deux fois `min-free-mb` | Métriques du nœud ou du volume | Les uploads échouent en `507` sous `min-free-mb`. |
| `status=5xx` dans les logs de requêtes | Logs | Problèmes de disque ou de permissions ; la cause est sur la ligne `ERROR`. |
| `ERROR audit log write failed` | Logs | La trace d'audit a un trou. |
| Rafales de `auth_failed` | Journal d'audit | Quelqu'un devine le token, ou un pipeline a un ancien token. |
| Nombreux `publish_refused` | Journal d'audit | Des pipelines sont cassés ; leur staging se remplit. |
| Taille du staging proche de `max-staging-mb` | `du` sur `bin.local/.uploads` | Les prochains uploads recevront `507`. |
