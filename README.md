# ha-linky-go

> Sync the Energy dashboard of **Home Assistant** with your **Linky** smart meter, in Go. Linky meters are French, and so is this documentation.

**ha-linky-go** synchronise les données de votre compteur Linky avec le tableau de bord Énergie de Home Assistant.

C'est un portage non officiel en Go de [ha-linky](https://github.com/bokub/ha-linky) 1.9.0, conçu pour consommer moins de ressources. Il s'utilise avec Docker, en mode standalone. Les données proviennent de [Conso API](https://conso.boris.sh/), le service de l'auteur de ha-linky.

|                                    | ha-linky | ha-linky-go |
| ---------------------------------- | -------- | ----------- |
| Mémoire au repos (`docker stats`)  | 26 Mio   | 3,7 Mio     |
| Image Docker                       | 273 Mo   | 7,5 Mo      |

> [!WARNING]
> Ce projet n'a pas encore de version stable. Il donne les mêmes résultats que ha-linky avec un vrai Home Assistant et des données simulées, mais il n'a pas encore été testé avec la vraie Conso API.

Si vous utilisez Home Assistant OS, préférez le projet d'origine : il s'installe comme une app (_add-on_), ce que ce portage ne propose pas. Merci de signaler les problèmes de ce portage ici, et non sur ha-linky.

## Installation

Il vous faut :

- un compteur Linky, avec la [collecte de la consommation horaire](https://github.com/bokub/ha-linky/wiki/Activer-la-collecte-de-la-consommation-horaire) activée sur votre espace client Enedis
- un token [Conso API](https://conso.boris.sh/)
- un jeton d'accès longue durée, à créer depuis votre profil Home Assistant

1. Récupérez le code :

   ```sh
   git clone https://github.com/maximerobine/ha-linky-go.git
   cd ha-linky-go
   ```

2. Dans ce dossier, créez un fichier `options.json` :

   ```json
   {
     "meters": [
       {
         "prm": "12345678901234",
         "token": "<token Conso API>",
         "name": "Consommation Linky",
         "action": "sync",
         "production": false
       }
     ],
     "costs": [
       { "price": 0.21, "before": "06:30" },
       { "price": 0.25, "after": "06:30" }
     ]
   }
   ```

   Le format est celui de ha-linky : toutes les options, dont les tarifs, sont décrites dans [sa documentation](https://github.com/bokub/ha-linky#configuration). `costs` est optionnel.

3. Créez un fichier `.env` contenant le jeton de Home Assistant : `HA_TOKEN=<jeton>`
4. Indiquez l'adresse de Home Assistant dans `docker-compose.yml`, puis lancez :

   ```sh
   docker compose up -d --build
   docker compose logs -f
   ```

Le premier lancement importe jusqu'à un an d'historique. Les données sont ensuite synchronisées tous les jours entre 6h et 7h30, avec un deuxième essai entre 9h et 10h30.

Il reste à [ajouter la statistique au tableau de bord Énergie](https://github.com/bokub/ha-linky#tableaux-de-bord).

## Migrer depuis ha-linky

Le fichier `options.json`, les variables d'environnement, les volumes `/data` et `/config` et les identifiants des statistiques sont les mêmes : votre historique et vos tableaux de bord sont conservés.

**Arrêtez d'abord ha-linky**, car les deux écriraient dans les mêmes statistiques.

## Lancement ponctuel

Avec `-once`, le programme fait une synchronisation puis s'arrête : rien ne reste en mémoire entre deux lancements. Par exemple avec cron :

```
17 6,9 * * * cd /chemin/vers/ha-linky-go && docker compose run --rm ha-linky -once
```

Choisissez une autre minute, pour répartir la charge de Conso API, et restez après 6h : rien n'est synchronisé avant.

## Import d'historique CSV

Pour importer plus d'un an de données, ou un historique horaire, montez sur `/config` un dossier contenant votre [export Enedis](https://github.com/bokub/ha-linky/wiki/T%C3%A9l%C3%A9charger-son-historique-au-format-CSV) (`historique_conso_<prm>*.csv` ou `historique_prod_<prm>*.csv`). Il n'est lu que pour un compteur sans statistiques : faites d'abord une remise à zéro si besoin.

## Remise à zéro

Donnez la valeur `"reset"` à l'`action` du compteur, puis lancez :

```sh
docker compose stop
docker compose run --rm ha-linky -once
```

Cela supprime les statistiques du compteur, coûts compris. Pour les réimporter, remettez `action` à `"sync"` et lancez `docker compose up -d`.

## Paramètres

| Variable           | Description                                                                     |
| ------------------ | ------------------------------------------------------------------------------- |
| `WS_URL`           | Websocket de Home Assistant, ex. `ws://192.168.1.10:8123/api/websocket`         |
| `SUPERVISOR_TOKEN` | Jeton d'accès longue durée de Home Assistant                                    |
| `TZ`               | Fuseau horaire du compteur, `Europe/Paris` par défaut dans l'image Docker       |
| `LOG_LEVEL`        | Niveau des logs : `debug`, `info` (par défaut), `warn` ou `error`               |
| `CONSO_API_URL`    | Autre adresse pour Conso API, pour les tests                                    |

Pour lancer le programme sans Docker, les options `-options` et `-csv-dir` remplacent les chemins par défaut, `/data/options.json` et `/config`.

Les logs ne montrent que les 4 derniers chiffres des PRM, pour pouvoir être partagés dans une issue.

## Différences avec ha-linky

- Les prix d'entités en c€/MWh sont convertis correctement (ha-linky les divise par 100 au lieu de 100 000).
- Les heures, dates et jours invalides dans `costs` sont signalés au démarrage au lieu d'être ignorés.
- L'échec d'une synchronisation quotidienne est affiché dans les logs, et un nouvel essai a lieu à la suivante, au lieu d'arrêter le programme.
- Un compteur dont le premier import n'a rien donné est réessayé tous les jours, et pas seulement au démarrage.

## Développement

```sh
go test ./...
```

## Licence

MIT, comme [ha-linky](https://github.com/bokub/ha-linky) de Boris K, dont ce programme est dérivé.
