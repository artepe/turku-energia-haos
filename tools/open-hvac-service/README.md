# Open HVAC Service

Paikallinen huoltotyökalu NIBE- ja Thermia-lämpöpumpuille Windows 11:een. Ohjelma on yksi
`OpenHVACService.exe`, joka ei vaadi asennusta. Se keskustelee pumpun kanssa suoraan Modbusilla
eikä käytä pilvipalveluja.

**Tila: ei testattu oikealla Windows-tietokoneella eikä oikealla lämpöpumpulla.** Testit on tehty vain
simulaattorilla ja automaattisesti. Vertaa ensin
muutamaa lukemaa pumpun omaan näyttöön ja pidä kirjoitus lukittuna, kunnes ne täsmäävät.

## Tuetut pumput

| Sarja | Mallit | Yhteys |
|---|---|---|
| NIBE S | S1155, S1255, S1156, S1256, S735, S320, S325, S330, S332, S2125, VVM S320/S325/S500, SMO S40 | Modbus TCP, valikko 7.5.9, ohjelmisto vähintään 2.2.1 |
| NIBE F | F1145, F1245, F1345, F1355, F1155, F1255, F370, F372, F470, F730, F750, VVM 225/310/320/325/500, SMO 20/40 | MODBUS 40 -lisävaruste ja USB–RS485-sovitin (9600 8N1) tai yhdyskäytävä |
| Thermia Genesis | Calibra, Atlas, Diplomat Inverter, Mega | Modbus TCP, BMS-asetus pumpun näytöltä (RTU: 19200 8E1) |

Vanhemmat Thermiat ilman Genesis-ohjausta eivät ole tuettuja, koska niissä ei ole tätä Modbus-liitäntää.

## Ominaisuudet

- Yleiskuva: lämmitys, käyttövesi, lämmönkeruu, kylmäpiiri ja kompressori sekä lämpötilojen kuvaaja
- Aktiiviset hälytykset ja niiden kuittaus. NIBEltä näkyy hälytysnumero, Thermialta hälytyksen nimi.
- Kaikki mallin tunnetut rekisterit: haku, luku ja vienti Exceliin (CSV)
- Asetusten muuttaminen
- Tapahtumaloki ja tulostettava huoltoraportti
- Simulaattori, jolla ohjelmaa voi kokeilla ilman pumppua

## Kirjoittamisen rajat

- Kirjoitus on lukittu jokaisen yhdistämisen jälkeen, ja jokainen muutos vahvistetaan erikseen.
- NIBEllä voi muuttaa vain rekistereitä, joille on julkaistu ala- ja yläraja. 32-bittiset ovat vain luettavia.
- Thermialla voi muuttaa vain lämmityksen ja käyttöveden sallintaa, huonelämpötilan asetusta, lämmityskauden
  rajaa ja käyttöveden käynnistys- ja pysäytyslämpötilaa. Niiden rajat ovat työkalun omia, eivät valmistajan.
- Arvo luetaan takaisin kirjoituksen jälkeen. Kuittaamatonta kirjoitusta ei toisteta automaattisesti.

Kylmäainepiirin työt ja sähkötyöt kuuluvat vain päteville asentajille.

## Käyttö

Lataus, asennus ja pumpun kytkentä: **[asennusohje](ASENNUS.md)**.

Käynnistä `OpenHVACService.exe`. Ohjelma avautuu omaan ikkunaansa ja sulkeutuu, kun ikkuna suljetaan.
Tiedostoa ei ole allekirjoitettu, joten Windows SmartScreen voi varoittaa siitä.

NIBE F -sarja vastaa yhteen rekisteriin kerrallaan, joten kaikkien rekisterien luku voi kestää useita minuutteja.

## Kehitys

Vaatii Go:n (versio `go.mod`-tiedostossa).

```sh
go test ./...
./build.sh               # dist/OpenHVACService.exe
go run . -no-browser     # tulostaa osoitteen, toimii myös Linuxissa ja macOS:ssä
```

Rekisteritaulukoiden lähteet ja lisenssit: [THIRD_PARTY.md](THIRD_PARTY.md). Oma koodi on MIT-lisensoitu kuten muu repositorio.
Ohjelma ei ole NIBEn tai Thermian tuote.
