---
title: Garanties et limites
sidebar_label: Limites
description: Ce que Local Registry garantit, comment, et les limites à connaître avant d'en dépendre.
---

Cette page présente ce que le registre garantit et les limites à prendre en compte avant de l’utiliser.

## Garanties

| Garantie | Comment |
| --- | --- |
| Un fichier en cours de réception n'est jamais visible. | Il est écrit dans `bin.local/.uploads-tmp/`, puis renommé dans le staging une fois complet et vérifié. |
| Une version apparaît complète, ou pas du tout. | La publication renomme tout le répertoire de staging dans l'arborescence publique en une seule opération. |
| Les fichiers publiés correspondent à leurs checksums. | Avant la publication, chaque fichier est vérifié contre le fichier de checksums envoyé. Sans lui, la publication calcule le sha256 de chaque fichier et écrit `checksums.txt`. |
| Les URL de téléchargement d'`artifacts.json` pointent vers les fichiers de la version. | Elles sont réécrites en staging, après la vérification de chaque fichier listé, avant que la version devienne visible. |
| La dernière version change en une étape. | Le nouveau `<product>/release.json` est écrit à côté de l'ancien, puis renommé par-dessus. |
| Une version publiée ne change jamais par l'API. | L'upload et la publication d'une version existante répondent `409`. |
| Des uploads en parallèle ne peuvent pas dépasser un quota ensemble. | Les quotas sont revérifiés sous le verrou d'upload. |
| Chaque publication est traçable. | Le journal d'audit l'enregistre, avec le sha256 de chaque fichier et le `token_id`, avant que le client reçoive sa réponse. |

Ces garanties tiennent à deux conditions :

- `bin.local/` est sur **un seul système de fichiers**, car les renommages ne sont atomiques qu'au sein d'un même système ;
- **un seul serveur** écrit dans un asset path donné, car le verrou d'upload vit dans le processus.

## Limites

### Contrôle d'accès

- **Les téléchargements signés (`storage-downloads: redirect`) exigent des clients qui suivent les redirections (`curl -L`) et joignent le bucket.** Une URL signée peut apparaître dans les logs d'un proxy jusqu'à son expiration.
- **Les lectures sont publiques par défaut.** Tout ce qui est sous `bin.local/assets/` et `assets/` se télécharge sans authentification, sauf si le serveur tourne avec `--anonymous-read=false`. Consultez [Protéger les lectures](operations/security.md#protéger-les-lectures).
- **Un token d'upload par serveur.** Tous les détenteurs du token d'upload le partagent, et il porte toutes les permissions. Utilisez des [utilisateurs Basic ou des tokens OAuth2](operations/authentication.md) pour distinguer les éditeurs.
- **Les permissions valent pour tout le registry.** `read` et `publish` ne peuvent pas encore être limités à un produit.
- **Pas encore de LDAP.** Les mots de passe sont vérifiés par les utilisateurs Basic, ou par un fournisseur d'identité avec la [connexion OIDC](operations/authentication.md#oidc).
- **La connexion OIDC garde les rôles de la connexion.** Un rôle retiré chez le fournisseur prend effet à la connexion suivante. La déconnexion du registry ne termine pas la session chez le fournisseur ; la [déconnexion chez le fournisseur](operations/authentication.md#se-déconnecter-chez-le-fournisseur) le fait, quand le fournisseur la propose (pas Dex).
- **Un token OAuth2 révoqué reste valide jusqu'à son expiration** : le serveur vérifie les tokens localement, sans interroger le fournisseur.
- **Sans TLS, le token circule en clair.** Activez HTTPS dans le serveur ou dans un proxy. Consultez [Sécurité](operations/security.md).
- **`X-Forwarded-For` est enregistré, pas vérifié.**

### Disponibilité et montée en charge

- **Une instance par asset path.** Il n'y a ni cluster ni réplication. La haute disponibilité passe par un redémarrage rapide sur le même volume, et par des sauvegardes.
- **Pas de cache sur disque.** Avec `storage-type: disk`, chaque requête lit le disque : les routes de produit et d'index parcourent les répertoires de version d'un produit à chaque appel. Avec un bucket, la liste des produits et les index sont gardés en mémoire pendant `storage-cache-ttl` (5 minutes par défaut) et vidés à chaque publication ; une modification faite à la main dans le bucket n'apparaît qu'après ce délai, ou après un redémarrage. Les fichiers eux-mêmes ne sont jamais mis en cache. Consultez [Réglages](reference/cli.md#réglages).
- **Pas de point de métriques.** Supervisez par `/healthz`, les logs de requêtes et le journal d'audit. Consultez [Supervision](operations/monitoring.md).

### Contenu

- **Pas de route de suppression**, ni pour le staging ni pour les versions publiées. Retirer une version est une opération manuelle sur le disque. Consultez [Stockage et sauvegarde](operations/storage-and-backup.md).
- **Les fichiers de plus de 200 Mio** partent en envoi de gros fichier, jusqu'à 1 Tio : localrectl le fait de lui-même. Consultez [Publier de gros fichiers](guides/publish-large-files.md).
- **Fichiers à plat uniquement.** Une version contient des fichiers, pas des répertoires : archivez un répertoire avant de le publier.
- **Sans `artifacts.json`, `os` et `arch` sont inconnus.** Le serveur déduit le type de chaque fichier de son nom seulement. Envoyez un `artifacts.json`, écrit à la main si besoin, quand les consommateurs ont besoin de la plateforme. Consultez [Publier des fichiers simples](guides/publish-plain-files.md).
- **Les versions publiées avant le standard `local-registry/v1`** n'ont pas de `release.json`. Elles ne sont pas listées par `/products` et `/<product>/index`, et ne peuvent pas être la latest.
- **Le journal d'audit n'est pas signé**, et une écriture ratée ne fait pas échouer la requête.
- **Les liens symboliques** ne sont contrôlés que sur les routes de téléchargement. Les routes du catalogue et d'upload suivent les liens trouvés sur le disque : gardez les liens hors de l'asset path.
- **La configuration et les certificats TLS sont lus au démarrage.** Un changement demande un redémarrage.

### Déprécié

- `POST /releases/{version}` ne lit que le produit `gitlab` et est dépréciée. Utilisez `POST /releases/{product}/{version}`. Consultez [Routes historiques](reference/api/legacy.md).
- `/artifacts/all` renvoie le contenu brut de chaque `artifacts.json`, `metadata.json` et fichier de checksums. C'est une vue bas niveau, destinée aux clients qui lisent ces fichiers directement ; les autres clients doivent utiliser [les routes de produit](reference/api/products.md).
