# Open HVAC Service – asennusohje (Windows 11)

> **Huomio: ohjelmaa ei ole testattu oikealla Windows-tietokoneella eikä oikealla lämpöpumpulla.**
> Testit on tehty vain simulaattorilla ja automaattisesti. Käytä omalla vastuulla, aloita pelkästä
> lukemisesta ja vertaa arvoja pumpun omaan näyttöön ennen kuin muutat asetuksia.

## 1. Lataa ohjelma

1. Kirjaudu GitHubiin ja avaa repositorion [Actions-sivulta Open HVAC Service](https://github.com/artepe/turku-energia-haos/actions/workflows/open-hvac-service.yml).
2. Avaa ylin vihreällä merkitty ajo ja lataa sivun alaosan **Artifacts**-kohdasta `OpenHVACService-win-x64`.
   Paketti säilyy 90 päivää. Vanhentuneen tilalle saa uuden ajamalla työn uudelleen.

## 2. Asenna

1. Napsauta zip-tiedostoa hiiren oikealla painikkeella ja valitse **Pura kaikki**.
2. Siirrä purettu kansio pysyvään paikkaan, esimerkiksi `Tiedostot\OpenHVACService`.
3. Kaksoisnapsauta `OpenHVACService.exe`. Ohjelma avautuu omaan ikkunaansa.
4. Halutessasi napsauta tiedostoa hiiren oikealla painikkeella ja valitse **Kiinnitä aloitusnäyttöön**.

Järjestelmänvalvojan oikeuksia ei tarvita. Poisto: sulje ohjelma ja poista kansio.

**Windows varoittaa tuntemattomasta julkaisijasta?** Ohjelmaa ei ole allekirjoitettu. Jos latasit sen yllä
olevasta osoitteesta, valitse **Lisätietoja → Suorita joka tapauksessa**. Jos Älykäs sovellusten hallinta
(Smart App Control) on päällä, se voi estää ohjelman kokonaan ilman ohitusmahdollisuutta.

## 3. Kokeile ilman pumppua

Valitse malli ja **Kokeile simulaattorilla**. Arvot ovat keksittyjä.

## 4. Yhdistä pumppuun

### NIBE S -sarja (verkko)

1. Liitä pumppu ja tietokone samaan lähiverkkoon. Verkkoasetukset ovat pumpun valikossa 5.2.
2. Kytke Modbus TCP/IP päälle valikossa 7.5.9. Siellä voi myös sallia pelkän lukemisen, mikä on hyvä aloitus.
3. Valitse ohjelmassa malli, kirjoita pumpun IP-osoite, jätä portiksi 502 ja osoitteeksi 1. Valitse **Yhdistä**.

### Thermia Genesis (verkko)

1. Liitä pumppu ja tietokone samaan lähiverkkoon.
2. Avaa pumpun näytöltä Asetukset → BMS ja valitse Modbus TCP/IP.
3. Valitse ohjelmassa malli, kirjoita pumpun IP-osoite, jätä portiksi 502 ja osoitteeksi 1. Valitse **Yhdistä**.

### NIBE F -sarja (MODBUS 40 ja USB–RS485)

MODBUS 40 -kortti kytketään pumpun sisälle. Anna kytkentä pätevän asentajan tehtäväksi ja katkaise pumpusta virta ennen kansien avaamista.

1. Asenna MODBUS 40 sen oman ohjeen mukaan ja aseta osoite valikossa 5.3.11 (yleensä 1).
2. Kytke sovittimen A, B ja GND kortin vastaaviin liittimiin.
3. Liitä sovitin tietokoneeseen. Laitehallinnan kohdassa **Portit (COM ja LPT)** pitää näkyä uusi COM-portti.
   Jos sitä ei näy, asenna sovittimen valmistajan ajuri.
4. Käynnistä ohjelma uudelleen, valitse malli, COM-portti, nopeus 9600 ja pariteetti Ei (8N1). Valitse **Yhdistä**.

## 5. Tarkista lukemat

Vertaa ulkolämpötilaa, menovettä ja käyttövettä pumpun omaan näyttöön. Pidä kirjoitus lukittuna, kunnes ne täsmäävät.

## Vianetsintä

| Ongelma | Tarkista |
|---|---|
| Yhteys osoitteeseen ei onnistu | IP-osoite, sama verkko (ei vierasverkko), Modbus päällä pumpussa |
| Pumppu ei vastaa sarjaväylässä | COM-portti, osoite, nopeus; kokeile vaihtaa A ja B keskenään |
| Tarkistussumma ei täsmää | Nopeus ja pariteetti, kaapelin pituus ja häiriöt, GND |
| Porttia ei saa auki | Toinen ohjelma käyttää samaa COM-porttia |
| Käyttötunnit tai käynnistykset mahdottomia (NIBE F) | Vaihda **Word swap** -valintaa |
| ”Ei saatavilla” tai ”ei anturia” | Pumpussa ei ole kyseistä rekisteriä tai anturia |

Älä avaa pumpun Modbus-porttia internetiin: Modbusissa ei ole salasanaa.
