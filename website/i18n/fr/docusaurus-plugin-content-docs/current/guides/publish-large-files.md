---
title: Publier de gros fichiers
description: Publier des fichiers de plusieurs gigaoctets, comme des modèles d'IA, de façon fiable et rapide.
sidebar_label: Publier de gros fichiers
---

Certains fichiers sont trop gros pour partir d'un seul coup : modèles d'IA, images disque, jeux de données, vidéos. Ils peuvent peser des dizaines ou des centaines de gigaoctets. Envoyé d'un seul bloc, un tel fichier prend des heures, et une seule coupure réseau oblige à tout recommencer.

Local Registry accepte ces fichiers par un **envoi de gros fichier** : le fichier est découpé en morceaux, les morceaux voyagent plusieurs à la fois, et le registre les rassemble. Une fois le fichier complet et vérifié, vous publiez la version comme d'habitude.

## Ce que ça change pour vous

| | Envoi habituel | Envoi de gros fichier |
| --- | --- | --- |
| Plus gros fichier | 200 Mio | 1 Tio |
| Vitesse | Un transfert à la fois | Plusieurs morceaux en même temps |
| Après une coupure réseau | Tout le fichier repart | Seuls les morceaux manquants repartent |
| Intégrité | Le fichier est vérifié | Chaque morceau, puis le fichier entier, est vérifié |

Rien ne change pour ceux qui téléchargent : une fois publié, un gros fichier est un fichier comme les autres.

## Comment ça marche, en bref

Pensez à un déménagement : au lieu d'un seul camion qui doit tout livrer en un voyage, le contenu part dans des cartons numérotés, sur plusieurs camionnettes à la fois.

1. **Le registre est prévenu de ce qui arrive** : le nom du fichier et sa taille. Il vérifie tout de suite qu'il a la place, pour que vous n'envoyiez jamais pendant des heures un fichier qui serait refusé à la fin.
2. **Les morceaux sont envoyés**, plusieurs à la fois, dans n'importe quel ordre. Chaque morceau est vérifié à son arrivée.
3. **Le registre rassemble le fichier** et vérifie qu'il est exactement l'original.
4. **Vous publiez la version**, comme pour n'importe quel fichier.

Si la connexion tombe, les morceaux déjà reçus sont gardés. L'envoi reprend avec les morceaux manquants seulement.

## Avec localrectl (recommandé)

[localrectl](../reference/localrectl.md), l'outil en ligne de commande du registre, fait tout cela pour vous. Aucune option à ajouter : vous publiez comme d'habitude, et chaque fichier de 100 Mio ou plus part en envoi de gros fichier.

```sh
localrectl publish ai-models --root ./model --version 1.0.0 --product-file registry.yaml
```

- **Le transfert s'est arrêté ?** Relancez la même commande. localrectl reprend là où il s'était arrêté.
- **Un registre plus ancien ?** localrectl s'en rend compte et envoie les fichiers de la façon habituelle.
- **Pour télécharger** un gros fichier, `localrectl download` le récupère aussi en plusieurs morceaux à la fois, reprend après une coupure et vérifie que le fichier est intact.

## Si vous n'utilisez pas localrectl

N'importe quel outil peut envoyer de gros fichiers : les étapes sont décrites pour les développeurs dans l'[API d'upload](../reference/api/upload.md#envoi-de-gros-fichiers).

## Avant de commencer : demandez à votre administrateur

Un gros fichier demande de la place. Le registre protège son disque par des limites, fixées par son administrateur :

- **La taille d'une version.** Par défaut, une version contient au plus 2 Gio, et l'ensemble des versions en attente de publication 10 Gio. Un modèle de 50 Gio demande des limites plus hautes.
- **L'espace disque libre.** Le registre doit avoir la place pour le fichier entier au moment où l'envoi commence.
- **Le nombre de gros envois simultanés** : 32 par défaut, pour tout le registre.

Les réglages de l'administrateur sont dans [Quotas et staging](../operations/quotas-and-staging.md).

## Questions

**Combien de temps un envoi interrompu est-il gardé ?**
24 heures après le dernier morceau reçu, par défaut. Ensuite il est supprimé, et l'envoi doit recommencer.

**Puis-je annuler un envoi ?**
Oui. Les morceaux déjà reçus sont supprimés. Avec localrectl, il suffit d'arrêter la commande : le registre supprime l'envoi de lui-même après 24 heures.

**Puis-je envoyer `registry.yaml` ou `CHANGELOG.md` de cette façon ?**
Non. Ces petits fichiers partent toujours de la façon habituelle. localrectl s'en charge.

**Puis-je ajouter un fichier à une version déjà publiée ?**
Non, comme pour tout fichier : une version publiée ne change jamais. Publiez une nouvelle version.
