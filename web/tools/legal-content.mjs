// Story 084: text of the privacy and terms pages. Written in sr-Latn and en; the sr-Cyrl pages are made from the
// sr-Latn text by gen-legal.mjs, so the two Serbian scripts can never say different things.
// Update rules: docs/privacy-page.md. Every claim was checked against the code and the ADRs (see that note).
//
// Tokens inside the strings (gen-legal.mjs replaces them):
//   {{EMAIL}} {{CTRL}}   contact address, controller name and address
//   {{N:Name}}           a company name (transliterated in the Cyrillic pages)
//   {{K:text}}           kept as written in every script (technical terms, the registered name)
//   {{L:privacy}}        link to the other page in the same language
//   {{POV}}              link to the Commissioner
//   {{A:dpa|label}}      link to Anthropic's data processing addendum
//   {{OC:id}}            HTML comment "OWNER-CHECK" for the owner (not visible on the page)

export const UPDATED = '2026-12-31';
export const CONTROLLER = { name: 'Kepler 22b', street: 'Branka Radičevića 57', town: 'Lazarevac', email: 'info@gdejemacker.rs' };
export const SITE = 'https://gdejemacker.rs';
export const NAMES = {
  Hetzner: 'Hetzner', Metoda: 'Метода', Anthropic: 'Anthropic', Google: 'Гугл', Apple: 'Епл', Microsoft: 'Мајкрософт', Mozilla: 'Мозила',
  Facebook: 'Фејсбук', Instagram: 'Инстаграм', TikTok: 'Тикток', Viber: 'Вајбер',
};

// What each OWNER-CHECK marker is about (English, for the owner). The same list is in ../pm/reports/084-dev-notes.md.
export const OWNER_CHECKS = {
  ctrl: 'Legal form and registration numbers (matični broj, PIB) of "Kepler 22b" are not on the page; add them if it is a registered business. Check whether a representative or data protection officer is needed.',
  anthropic: 'Anthropic as processor: confirm the commercial terms, data processing terms and retention you actually have, before publishing the sentence that only moderation data goes there.',
  transfer: 'Transfer to the USA: the text states Anthropic\'s data processing addendum with EU standard contractual clauses, 30-day deletion and its exceptions (PM facts, 31 Dec 2026). It does not claim this satisfies Serbian law. A lawyer should confirm the safeguard is enough under the Serbian law (čl. 63-65).',
  push: 'Push services (Google, Apple, Microsoft, Mozilla) may handle the device address outside Serbia and the EU. Confirm the wording is enough.',
  basis: 'Legal basis per purpose is a proposal, not legal advice. A lawyer should confirm it.',
  stats: 'Statistics are called anonymous. The daily visitor count uses a keyed fingerprint of address and browser in memory (ADR 0010). Confirm "anonymous" is the right word.',
  proof: 'Identification for rights requests without accounts: the manage link is the proof, otherwise we may ask for more. Confirm the process.',
  age: 'Minimum age 15 for giving consent alone (čl. 16). Confirm the wording for posting and for alerts.',
  licence: 'Licence to display posts: not in the story, added because the site must show what people post. Confirm.',
  liability: 'Limits of liability and the governing-law sentence are standard wording, not checked by a lawyer.',
  law: 'Governing law is Serbian law; no court named. Confirm.',
  authorities: 'Not said on the page: disclosure to authorities and takedown evidence (ADR 0002 lists it as a legal backlog item). Decide whether to add a sentence.',
};

const sr = {
  ui: {
    htmlLang: 'sr-Latn', ogLocale: 'sr_RS', brand: 'Gde je Mačker', home: 'Nazad na mapu',
    updated: 'Poslednja izmena:', dateText: '31. decembar 2026.',
    langNav: 'Jezik i pismo', langNames: { 'sr-Latn': 'Latinica', 'sr-Cyrl': 'Ćirilica', en: 'English' },
    pageNav: 'Pravne informacije', privacy: 'Privatnost', terms: 'Uslovi korišćenja',
    contactH: 'Kontakt', contactP: 'Pitanja i zahtevi:', ctrlLabel: 'Rukovalac podacima:',
    commissioner: 'Poverenik za informacije od javnog značaja i zaštitu podataka o ličnosti',
  },
  privacy: {
    title: 'Politika privatnosti | Gde je Mačker',
    desc: 'Ko vodi Gde je Mačker, koje podatke čuvamo, koliko dugo, ko ih još vidi i kako ostvarujete svoja prava.',
    h1: 'Politika privatnosti',
    summaryH: 'Ukratko',
    summary: [
      'Nema naloga, reklama ni kolačića, niti nas prate druge firme.',
      'Oglas je javan za sve dok traje. U bazi čuvamo tačnu tačku, ali ko dobija obaveštenje računa se iz mesta zaokruženog na oko 100 m, koje vidi i javnost. Najbliži grad na stranici za deljenje i gruba statistika (oblast oko 5 km) računaju se iz mesta zaokruženog na oko 100 m, koje vidi i javnost.',
      'Kontakt je neobavezan. Ako ga upišete, javan je.',
      'Obaveštenja: čuvamo adresu vašeg pregledača, do pet oblasti manjih od kilometra i poluprečnik koji ste izabrali (2, 5 ili 10 km), nikad tačno mesto.',
      'Oglas traje 30 dana i briše se 14 dana posle isteka. Dugme „Obriši oglas“ briše ga odmah.',
      'Za automatsku proveru, tekst i fotografije oglasa šalju se kompaniji {{N:Anthropic}} u SAD. Kontakt, mesto i broj čipa se ne šalju.',
      'Vaša prava i pitanja: pišite na {{EMAIL}}.',
    ],
    sections: [
      { h: 'Ko smo', body: [
        ['p', 'Podatke obrađuje (rukovalac): {{CTRL}}. {{OC:ctrl}}'],
        ['p', 'E-pošta: {{EMAIL}}.'],
        ['p', 'Gde je Mačker je besplatna usluga. Nemamo naloge, ne prodajemo podatke i ne prikazujemo reklame. Ovaj tekst važi uz {{L:terms|Uslove korišćenja}}.'],
      ] },
      { h: 'Kad objavite oglas', body: [
        ['p', 'Čuvamo ono što upišete i postavite:'],
        ['ul', [
          'vrstu životinje, ime, opis, pol, da li je kastriran/sterilisan, da li izlazi napolje, kada je viđen i da li je čipovan;',
          'fotografije. Vaš uređaj ih smanjuje, a mi ih ponovo snimamo i pri tom brišemo podatke upisane u fotografiju, na primer mesto snimanja. Na slici i dalje mogu da se vide ljudi, kućni brojevi i slično;',
          'mesto gde je ljubimac viđen. U bazi čuvamo tačnu tačku, ali ko dobija obaveštenje računa se iz mesta zaokruženog na oko 100 m, koje vidi i javnost. Najbliži grad na stranici za deljenje i gruba statistika (oblast oko 5 km) računaju se iz mesta zaokruženog na oko 100 m, koje vidi i javnost;',
          'kontakt, ako ga upišete. Prikazuje se iza dugmeta „Prikaži kontakt“, ali ga može dobiti svako ko otvori oglas;',
          'tajni link za upravljanje oglasom. Čuvamo samo njegov otisak (heš), ne i sam link. Zato vam ga ne možemo vratiti ako ga izgubite.',
        ]],
        ['p', 'Oglas je javan za sve dok traje, i za ljude koji nisu na sajtu. Svrha je da ljudi vide oglas i pomognu da se ljubimac vrati.'],
      ] },
      { h: 'Broj čipa', body: [
        ['p', 'Broj čipa možete da upišete ako je ljubimac čipovan. Ne čuvamo sam broj, nego samo njegov otisak napravljen tajnim ključem ({{K:HMAC}}). Otisak se nikad ne prikazuje. Služi da prepoznamo kad izgubljeni i pronađeni oglas imaju isti broj, pa obavestimo vlasnike tih oglasa.'],
        ['p', 'Ko piše poruku uz pronađeni oglas, može da upiše broj čipa da pokaže da je ljubimac njegov. Poredimo otisak i čuvamo samo odgovor da ili ne. Broj se ne čuva. Vlasnik oglasa vidi samo da li se broj poklapa.'],
        ['p', 'Otisak se briše kad oglas označite kao pronađen ili kad se oglas obriše.'],
      ] },
      { h: 'Privatne poruke', body: [
        ['p', 'Svako može da ostavi kratku privatnu poruku uz oglas, do 500 znakova. Vidi je samo ko ima link za upravljanje oglasom. Čuvamo tekst poruke i vreme. Ne čuvamo ko je poslao poruku.'],
        ['p', 'Poruke proveravaju jednostavna automatska pravila: poruka sa vezom (linkom) čeka dok je čovek ne pregleda. Poruke se ne šalju kompaniji {{N:Anthropic}}. Poruke koje su zadržane ili prijavljene čitamo mi.'],
        ['p', 'Poruka se briše kad se obriše oglas. Vlasnik oglasa može da obriše poruke koje vidi, ali ne i zadržane ili odbijene: one ostaju dok se ne obriše oglas. Vlasnik može da uključi obaveštenje o novoj poruci. Tada uz oglas čuvamo adresu njegovog pregledača za obaveštenja, bez teksta poruke.'],
      ] },
      { h: 'Obaveštenja o nestalim ljubimcima', body: [
        ['p', 'Obaveštenja uključujete sami, zvonom u aplikaciji. Čuvamo:'],
        ['ul', [
          'adresu vašeg pregledača za obaveštenja i ključeve za šifrovanje (daje ih vaš pregledač);',
          'do pet oblasti (ćelija) oko mesta koja ste označili (na primer kuća, posao), svaka veličine oko 0,6 × 0,9 km, i uz svaku poluprečnik koji ste izabrali: 2, 5 ili 10 km. Pin i naziv mesta ostaju samo na vašem uređaju i ne šalju se. Tačno mesto ne napušta vaš uređaj;',
          'jezik i vrstu životinje koju pratite (pas, mačka ili oba);',
          'vreme poslednje upotrebe;',
          'spisak poslatih obaveštenja (oglas i vreme, bez teksta), najviše 2 dana. Služi da ne pošaljemo isto dvaput i da ne pošaljemo više od 10 obaveštenja dnevno.',
        ]],
        ['p', 'Ne tražimo ime ni broj telefona. Obaveštenja možete da isključite u svakom trenutku, zvonom. Tada odmah brišemo vašu registraciju. Ako 60 dana ne otvorite sajt, brišemo je sami.'],
        ['p', 'Obaveštenje do vas stiže preko usluge vašeg pregledača ({{N:Google}}, {{N:Mozilla}}, {{N:Apple}} ili {{N:Microsoft}}). Oni vide adresu uređaja, vreme i veličinu poruke i adresu našeg servera. Sadržaj ne vide, jer je šifrovan. {{OC:push}}'],
      ] },
      { h: 'Prijave oglasa', body: [
        ['p', 'Možete da prijavite oglas. Čuvamo razlog (do 500 znakova), vreme i otisak onoga ko prijavljuje. Otisak pravimo od IP adrese ključem koji se menja svakog dana i živi samo u memoriji. Zato se ne može povezati među danima i ne može se vratiti u adresu.'],
        ['p', 'Ako tri različite osobe prijave isti oglas u roku od 24 sata, oglas se sakriva dok ga čovek ne pregleda. Prijave se brišu zajedno sa oglasom.'],
      ] },
      { h: 'Statistika', body: [
        ['p', 'Brojimo posete da bismo poboljšali sajt. Čuvamo samo dnevne zbirove: koliko je ljudi otvorilo sajt, jezik, telefon ili računar, odakle su stigli (direktno, {{N:Google}}, {{N:Instagram}}, {{N:Facebook}}, {{N:TikTok}}, {{N:Viber}} ili drugo), koji je grad izabran, koje se funkcije koriste (filteri, deljenje, plakat, poruke), koliko je oglasa započeto i objavljeno i koliko je puta uključeno obaveštenje. Nema podataka o pojedincu, nema IP adrese i nema vremena preciznijeg od dana. {{OC:stats}}'],
        ['p', 'Na vašem uređaju za ovo ne ostaje ništa. Ništa se ne šalje ako su uključeni {{K:Do Not Track}} ili {{K:Global Privacy Control}}, a naš server takve zahteve i ne broji.'],
        ['p', 'Da bismo izbrojali različite posetioce u jednom danu, server u memoriji drži otisak (iz adrese i podataka o pregledaču) napravljen ključem koji se menja svake ponoći. Na kraju dana ostaje samo broj, a otisci se brišu.'],
        ['p', 'Kad se oglas zatvori, čuvamo jedan anonimni red bez veze sa oglasom: vrstu, ishod (pronađen, istekao ili uklonjen), širu oblast (oko 5 km ili opštinu), mesec, koliko je dana trajao, broj fotografija, da li je bio upisan kontakt i veličinu oblasti obaveštenja. Ne vidi se ko ni gde tačno. Ovi brojevi ostaju.'],
        ['p', 'Kad označite da je ljubimac pronađen, možemo da sačuvamo i udaljenost do mesta nalaza, kao anonimni broj bez veze sa oglasom, ali je sadašnja aplikacija ne šalje.'],
      ] },
      { h: 'IP adresa i mapa', body: [
        ['p', 'IP adresu vaše veze koristimo samo kratko, u memoriji servera, da zaustavimo zloupotrebu (na primer previše poruka ili prijava). Tada je pretvaramo u otisak. Ne upisujemo je u bazu i ne beležimo je u dnevnike (logove) servera.'],
        ['p', 'Dok pomerate mapu, server dobija oblast koju gledate da bi vam poslao oglase. Ne čuvamo je i ne beležimo, a u dnevnicima ostaje samo putanja stranice, bez parametara. Položaj uređaja (dugme „Moja lokacija“) koristi samo vaš pregledač, ako dozvolite.'],
      ] },
      { h: 'Na vašem uređaju', body: [
        ['p', 'Nema kolačića. Pregledač čuva:'],
        ['ul', [
          'linkove za upravljanje oglasima koje ste objavili ({{K:localStorage}});',
          'izabrani jezik i grad;',
          'podešavanja obaveštenja: mesta koja ste označili (pin, naziv, oblast i poluprečnik), vrstu životinje, jezik, vreme poslednje prijave i spisak oglasa za koje ste uključili obaveštenje o porukama. Kopija oblasti i poluprečnika, vrste i jezika (bez pina i naziva) ide u {{K:IndexedDB}} da bi obaveštenja radila i kad je sajt zatvoren;',
          'nedovršen oglas, samo u ovoj kartici dok je ne zatvorite ({{K:sessionStorage}}): tekst, kontakt i tačno mesto koje ste označili. Fotografije i broj čipa se ne čuvaju.',
        ]],
        ['p', 'Ako obrišete podatke sajta u pregledaču, sve ovo nestaje, pa gubite i linkove za upravljanje. Mapa, fontovi i slike dolaze sa našeg servera. Dugmad za deljenje vode na tuđi sajt tek kad kliknete na njih.'],
      ] },
      { h: 'Koliko dugo čuvamo podatke', body: [
        ['ul', [
          'Oglas traje 30 dana, a možete ga obnoviti. Brišemo ga 14 dana posle isteka, zajedno sa fotografijama, porukama, prijavama, kontaktom i otiskom čipa. Isto važi kad označite da je ljubimac pronađen (osim ako izaberete odeljak opisan niže).',
          'Dugme „Obriši oglas“ briše oglas odmah.',
          'Ako označite da je ljubimac pronađen i izaberete odeljak „Pomogli smo da se pronađu“, ostaju samo ime i jedna fotografija, dok ih vi ne obrišete. Sve ostalo brišemo odmah, osim prijava tog oglasa (razlog i otisak prijavioca): one ostaju dok se sačuvani oglas ne obriše. Dok je prijava otvorena, sačuvani oglas je sakriven.',
          'Fotografije koje niste priložili oglasu brišemo posle oko 1 sata.',
          'Registracija za obaveštenja: 60 dana posle poslednje upotrebe ili odmah kad isključite obaveštenja.',
          'Spisak poslatih obaveštenja: 2 dana.',
          'Anonimni brojevi (statistika i ishodi): ostaju.',
          'Rezervne kopije baze (bez fotografija) su šifrovane. Čuvamo 14 dnevnih i 8 nedeljnih kopija. Obrisan oglas nestaje iz poslednje kopije najkasnije za oko 9 nedelja. Kopije koristimo samo za oporavak posle kvara.',
        ]],
        ['p', 'Kopije koje prave drugi (snimci ekrana, pregledi linka na društvenim mrežama, odštampani plakati) nisu pod našom kontrolom.'],
      ] },
      { h: 'Ko još vidi podatke', body: [
        ['ul', [
          '{{N:Hetzner}} Online (Nemačka): iznajmljuje nam servere i skladište fotografija. Server i fotografije su u Nemačkoj.',
          'Rezervne kopije: šifrovane kopije baze čuvamo kod {{N:Hetzner}}-a u Finskoj, u posebnom skladištu odvojenom od fotografija.',
          '{{N:Anthropic}} (SAD): automatska provera oglasa. Dobija podatak da li je ljubimac izgubljen ili pronađen, vrstu životinje, ime, opis i fotografije (smanjene, najviše 10). Ne dobija kontakt, mesto, broj čipa, link za upravljanje ni IP adresu. Ne dobija privatne poruke. {{OC:anthropic}}',
          'Usluge obaveštenja pregledača ({{N:Google}}, {{N:Mozilla}}, {{N:Apple}}, {{N:Microsoft}}): adresa uređaja i šifrovan sadržaj.',
          '{{N:Metoda}} ({{K:metoda.rs}}, Srbija): pružalac e-pošte. Pisma koja pošaljete na {{EMAIL}} prolaze kroz njegov sistem.',
        ]],
        ['p', 'Ne koristimo reklamne ni analitičke usluge drugih firmi. Mapa i fontovi su na našem serveru.'],
      ] },
      { h: 'Prenos u inostranstvo', body: [
        ['p', 'Kompanija {{N:Anthropic}} je u SAD. Tamo odlaze tekst i fotografije oglasa radi automatske provere. SAD su van Evropske unije i van Srbije. Ugovorna strana je {{N:Anthropic}}, PBC (SAD). Njeni komercijalni uslovi sadrže ugovor o obradi podataka ({{A:dpa|dodatak o obradi podataka}}) sa standardnim ugovornim klauzulama Evropske unije. Primljene podatke briše u roku od 30 dana. Duže ih čuva samo zbog kršenja svojih pravila korišćenja ili ako zakon to zahteva. {{OC:transfer}}'],
      ] },
      { h: 'Zašto smemo da obrađujemo podatke', body: [
        ['ul', [
          'Oglas i poruke: usluga koju ste tražili.',
          'Obaveštenja: vaša saglasnost. Možete da je povučete u svakom trenutku, isključivanjem zvona u aplikaciji.',
          'Zaštita od zloupotrebe (automatska provera, prijave, ograničenje broja zahteva): naš opravdani interes da sajt ostane bezbedan i tačan.',
          'Statistika: naš opravdani interes da poboljšamo sajt. Čuvaju se samo zbirovi.',
          'Rezervne kopije: naš opravdani interes da sajt prebrodi kvar. {{OC:basis}}',
        ]],
      ] },
      { h: 'Automatska provera oglasa', body: [
        ['p', 'Svaki novi ili izmenjen oglas prolazi automatsku proveru. Prvo se primenjuju jednostavna pravila (veze, brojevi telefona, uvredljive i prevarantske reči), a zatim program veštačke inteligencije čita tekst i fotografije.'],
        ['p', 'Oglas se prikazuje odmah, a obaveštenje se šalje tek kad provera odobri oglas. Provera može da zadrži oglas (sakrije ga dok ga čovek ne pogleda) ili da ga odbije. Ništa se ne odobrava bez provere.'],
        ['p', 'Ako se ne slažete sa odlukom, pišite na {{EMAIL}}. Čovek će ponovo pogledati oglas.'],
      ] },
      { h: 'Vaša prava', body: [
        ['p', 'Imate pravo na pristup svojim podacima, ispravku, brisanje, ograničenje obrade, prigovor i prenosivost. Saglasnost možete da povučete u svakom trenutku. Pišite na {{EMAIL}}.'],
        ['p', 'Nemamo naloge, pa ne znamo ko ste. Da bismo znali da je oglas vaš, dovoljan je link za upravljanje. Većinu stvari možete i sami: izmena, obnova i brisanje oglasa rade preko tog linka, a obaveštenja se isključuju zvonom. Ako nemate link, pošaljite nam link javne stranice oglasa. Možda ćemo tražiti još neku potvrdu da je oglas vaš. {{OC:proof}}'],
        ['p', 'Ako smatrate da smo prekršili vaša prava, možete da se žalite: {{POV}}.'],
      ] },
      { h: 'Šta ako ne date podatke', body: [
        ['p', 'Kontakt je neobavezan. Bez mesta oglas ne može da se objavi. Bez vaše dozvole ne šaljemo obaveštenja, a sajt radi i bez njih.'],
      ] },
      { h: 'Mlađi od 15 godina', body: [
        ['p', 'Saglasnost sami možete da date od 15. godine (čl. 16 Zakona o zaštiti podataka o ličnosti). Mlađi treba da pitaju roditelja ili staratelja pre nego što uključe obaveštenja. {{OC:age}}'],
      ] },
      { h: 'Izmene', body: [
        ['p', 'Kad promenimo način na koji obrađujemo podatke, menjamo ovu stranicu i datum poslednje izmene. {{OC:authorities}}'],
      ] },
    ],
  },
  terms: {
    title: 'Uslovi korišćenja | Gde je Mačker',
    desc: 'Pravila korišćenja sajta Gde je Mačker: besplatna usluga, istinit oglas, zabranjene objave i prijava oglasa.',
    h1: 'Uslovi korišćenja',
    summaryH: 'Ukratko',
    summary: [
      'Besplatna usluga. Ne možemo da garantujemo da će ljubimac biti pronađen.',
      'Pišite istinu. Objavljujte samo svoje fotografije ili one koje smete da koristite.',
      'Bez uvreda, prevara i prodaje životinja. Ne objavljujte tuđe lične podatke.',
      'Nikad ne uplaćujte novac unapred nekome ko kaže da je našao ljubimca.',
    ],
    sections: [
      { h: 'O usluzi', body: [
        ['p', 'Gde je Mačker je besplatna mapa nestalih i pronađenih pasa i mačaka u Srbiji. Uslugu pruža {{CTRL}}, {{EMAIL}}.'],
        ['p', 'Usluga se pruža onakva kakva jeste. Ne garantujemo da će ljubimac biti pronađen, da će obaveštenje stići ni da će sajt uvek raditi.'],
      ] },
      { h: 'Šta smete da objavite', body: [
        ['ul', [
          'Pišite istinu. Mesto i vreme treba da budu stvarni.',
          'Objavljujte samo svoje fotografije ili one koje smete da koristite.',
          'Ne objavljujte tuđe lične podatke (telefon, adresu, fotografiju osobe) bez pristanka te osobe.',
          'Bez uvreda, pretnji i govora mržnje.',
          'Bez prevara i lažnih oglasa.',
          'Bez prodaje i ustupanja životinja za novac.',
        ]],
        ['p', 'Vi odgovarate za ono što objavite.'],
        ['p', 'Objavom nam dajete pravo da prikažemo vaš oglas na sajtu i u obaveštenjima dok traje. Tekst i fotografije ostaju vaši. {{OC:licence}}'],
      ] },
      { h: 'Prijava i uklanjanje', body: [
        ['p', 'Svako može da prijavi oglas dugmetom „Prijavi oglas“. Oglas ili poruku možemo da sakrijemo, odbijemo ili obrišemo, na primer ako krši ova pravila ili ako ga automatska provera zadrži. Ako se ne slažete, pišite na {{EMAIL}}. Čovek će ponovo pogledati.'],
      ] },
      { h: 'Oprez', body: [
        ['p', '<strong>Nikad ne uplaćujte novac unapred</strong> nekome ko kaže da je našao vašeg ljubimca, bilo za prevoz, nagradu ili veterinara. Ne šaljite lična dokumenta. Sastanite se na javnom mestu.'],
      ] },
      { h: 'Odgovornost', body: [
        ['p', 'Ne odgovaramo za ono što korisnici objave ni za dogovore među korisnicima. U meri u kojoj zakon dozvoljava, ne odgovaramo za štetu zbog korišćenja sajta. {{OC:liability}}'],
      ] },
      { h: 'Uzrast', body: [
        ['p', 'Saglasnost sami možete da date od 15. godine (čl. 16 Zakona o zaštiti podataka o ličnosti). Mlađi treba da pitaju roditelja ili staratelja. {{OC:age}}'],
      ] },
      { h: 'Podaci o ličnosti', body: [
        ['p', 'Šta čuvamo i koliko dugo, piše na stranici {{L:privacy|Privatnost}}.'],
      ] },
      { h: 'Merodavno pravo', body: [
        ['p', 'Primenjuje se pravo Republike Srbije. {{OC:law}}'],
      ] },
      { h: 'Izmene', body: [
        ['p', 'Kad promenimo uslove, menjamo ovu stranicu i datum poslednje izmene.'],
      ] },
    ],
  },
};

const en = {
  ui: {
    htmlLang: 'en', ogLocale: 'en_GB', brand: 'Gde je Mačker', home: 'Back to the map',
    updated: 'Last changed:', dateText: '31 December 2026',
    langNav: 'Language and script', langNames: { 'sr-Latn': 'Latinica', 'sr-Cyrl': 'Ćirilica', en: 'English' },
    pageNav: 'Legal information', privacy: 'Privacy', terms: 'Terms of use',
    contactH: 'Contact', contactP: 'Questions and requests:', ctrlLabel: 'Data controller:',
    commissioner: 'Commissioner for Information of Public Importance and Personal Data Protection',
  },
  privacy: {
    title: 'Privacy policy | Gde je Mačker',
    desc: 'Who runs Gde je Mačker, what data we keep, for how long, who else sees it and how you can use your rights.',
    h1: 'Privacy policy',
    summaryH: 'In short',
    summary: [
      'No accounts, no ads and no cookies, and no other company tracks you through us.',
      'A post is public to everyone while it is up. We keep the exact point in the database, but who gets an alert is worked out from the place rounded to about 100 m, which the public also sees. The nearest town on the share page and the rough statistics (an area of about 5 km) are worked out from the place rounded to about 100 m, which the public also sees.',
      'Contact is optional. If you write one, it is public.',
      'Alerts: we keep your browser\'s push address, up to five areas smaller than a kilometre and the radius you chose (2, 5 or 10 km), never the exact place.',
      'A post lasts 30 days and is deleted 14 days after it ends. The "Delete post" button deletes it at once.',
      'For the automatic check, the text and photos of a post go to {{N:Anthropic}} in the USA. Contact, place and chip number do not.',
      'Your rights and questions: write to {{EMAIL}}.',
    ],
    sections: [
      { h: 'Who we are', body: [
        ['p', 'The data is handled by (the controller): {{CTRL}}. {{OC:ctrl}}'],
        ['p', 'Email: {{EMAIL}}.'],
        ['p', 'Gde je Mačker is a free service. We have no accounts, we do not sell data and we show no ads. This text applies together with the {{L:terms|Terms of use}}.'],
      ] },
      { h: 'When you publish a post', body: [
        ['p', 'We keep what you type and upload:'],
        ['ul', [
          'the kind of animal, name, description, sex, whether it is neutered, whether it goes outside, when it was seen and whether it is microchipped;',
          'photos. Your device makes them smaller, and we save them again and in doing so remove the data written into the photo, such as where it was taken. The picture itself can still show people, house numbers and the like;',
          'the place where the pet was seen. The database keeps the exact point, but who gets an alert is worked out from the place rounded to about 100 m, which the public also sees. The nearest town on the share page and the rough statistics (an area of about 5 km) are worked out from the place rounded to about 100 m, which the public also sees;',
          'contact, if you write one. It is shown behind a "Show contact" button, but anyone who opens the post can get it;',
          'a secret manage link. We keep only its fingerprint (hash), not the link itself. So we cannot give it back to you if you lose it.',
        ]],
        ['p', 'A post is public to everyone while it is up, also to people who are not on the site. The purpose is that people see the post and help the pet get home.'],
      ] },
      { h: 'Chip number', body: [
        ['p', 'You can enter the chip number if the pet is microchipped. We do not keep the number itself, only a fingerprint made with a secret key ({{K:HMAC}}). The fingerprint is never shown. It lets us notice when a lost post and a found post have the same number, so we can tell the owners of those posts.'],
        ['p', 'Someone who writes a message to a found post can enter a chip number to show the pet is theirs. We compare fingerprints and keep only the answer yes or no. The number is not kept. The owner of the post sees only whether the number matches.'],
        ['p', 'The fingerprint is deleted when you mark the post as found, or when the post is deleted.'],
      ] },
      { h: 'Private messages', body: [
        ['p', 'Anyone can leave a short private message on a post, up to 500 characters. Only the person with the manage link can see it. We keep the message text and the time. We do not keep who sent it.'],
        ['p', 'Simple automatic rules check messages: a message with a link waits until a person has read it. Messages are not sent to {{N:Anthropic}}. We read messages that are held or reported.'],
        ['p', 'A message is deleted when the post is deleted. The owner of the post can delete the messages they can see, but not held or rejected ones: those stay until the post is deleted. The owner can turn on a notice for new messages. Then we keep the address of their browser for notifications with that post, without the message text.'],
      ] },
      { h: 'Alerts about lost pets', body: [
        ['p', 'You turn alerts on yourself, with the bell in the app. We keep:'],
        ['ul', [
          'the address of your browser for notifications, and encryption keys (your browser gives them);',
          'up to five areas (cells) around the places you marked (for example home, work), each about 0.6 × 0.9 km, and for each the radius you chose: 2, 5 or 10 km. The pin and the name of a place stay only on your device and are never sent. The exact place never leaves your device;',
          'the language and the animal you follow (dog, cat or both);',
          'the time of last use;',
          'a list of sent alerts (post and time, no text), for 2 days at most. It stops us from sending the same alert twice and from sending more than 10 a day.',
        ]],
        ['p', 'We do not ask for a name or a phone number. You can turn alerts off at any time with the bell. We then delete your registration at once. If you do not open the site for 60 days, we delete it ourselves.'],
        ['p', 'An alert reaches you through the service of your browser ({{N:Google}}, {{N:Mozilla}}, {{N:Apple}} or {{N:Microsoft}}). They see the device address, the time and size of the message and the address of our server. They cannot see the content, because it is encrypted. {{OC:push}}'],
      ] },
      { h: 'Reports', body: [
        ['p', 'You can report a post. We keep the reason (up to 500 characters), the time and a fingerprint of the person reporting. We make the fingerprint from the IP address with a key that changes every day and lives only in memory. So it cannot be linked across days, and it cannot be turned back into an address.'],
        ['p', 'If three different people report the same post within 24 hours, the post is hidden until a person has looked at it. Reports are deleted together with the post.'],
      ] },
      { h: 'Statistics', body: [
        ['p', 'We count visits to improve the site. We keep only daily totals: how many people opened the site, the language, phone or computer, where they came from (direct, {{N:Google}}, {{N:Instagram}}, {{N:Facebook}}, {{N:TikTok}}, {{N:Viber}} or other), which city was picked, which features are used (filters, sharing, poster, messages), how many posts were started and published and how many times alerts were turned on. There is no data about a single person, no IP address and no time more precise than a day. {{OC:stats}}'],
        ['p', 'Nothing is left on your device for this. Nothing is sent if {{K:Do Not Track}} or {{K:Global Privacy Control}} is on, and our server does not count such requests either.'],
        ['p', 'To count different visitors in one day, the server keeps in memory a fingerprint (made from the address and browser details) with a key that changes every midnight. At the end of the day only the number is kept, and the fingerprints are deleted.'],
        ['p', 'When a post is closed, we keep one anonymous row with no link to the post: the kind, the outcome (found, expired or removed), a wider area (about 5 km, or the municipality), the month, how many days it lasted, the number of photos, whether a contact was written and the size of the alert area. It does not show who or exactly where. These numbers stay.'],
        ['p', 'When you mark a pet as found, we may also keep the distance to where it was found, as an anonymous number with no link to the post, but the current app does not send it.'],
      ] },
      { h: 'IP address and the map', body: [
        ['p', 'We use the IP address of your connection only briefly, in the server\'s memory, to stop abuse (for example too many messages or reports). We then turn it into a fingerprint. We do not write it to the database and we do not record it in the server logs.'],
        ['p', 'While you move the map, the server receives the area you are looking at so it can send you posts. We do not keep or record it, and the logs hold only the page path, without parameters. The position of your device (the "My location" button) is used only by your browser, if you allow it.'],
      ] },
      { h: 'On your device', body: [
        ['p', 'There are no cookies. Your browser keeps:'],
        ['ul', [
          'the manage links of the posts you published ({{K:localStorage}});',
          'the language and the city you picked;',
          'alert settings: the places you marked (pin, name, area and radius), the animal, the language, the time of last registration and the list of posts for which you turned on message notifications. A copy of the areas and radii, animal and language (without pin and name) goes to {{K:IndexedDB}} so alerts work while the site is closed;',
          'an unfinished post, in this tab only until you close it ({{K:sessionStorage}}): the text, the contact and the exact place you marked. Photos and the chip number are not kept.',
        ]],
        ['p', 'If you clear the site data in your browser, all of this disappears, and you also lose the manage links. The map, fonts and images come from our own server. Share buttons take you to another site only when you click them.'],
      ] },
      { h: 'How long we keep data', body: [
        ['ul', [
          'A post lasts 30 days and you can renew it. We delete it 14 days after it ends, together with photos, messages, reports, contact and the chip fingerprint. The same applies when you mark the pet as found (unless you choose the section described below).',
          'The "Delete post" button deletes the post at once.',
          'If you mark the pet as found and choose the "We helped them get found" section, only the name and one photo stay, until you delete them. We delete everything else at once, except the reports of that post (the reason and a fingerprint of the reporter): they stay until the kept post is deleted. While a report is open, the kept post is hidden.',
          'Photos you did not attach to a post are deleted after about 1 hour.',
          'An alert registration: 60 days after last use, or at once when you turn alerts off.',
          'The list of sent alerts: 2 days.',
          'Anonymous numbers (statistics and outcomes): they stay.',
          'Database backups (without photos) are encrypted. We keep 14 daily and 8 weekly copies. A deleted post is gone from the last copy after at most about 9 weeks. We use the copies only to recover after a failure.',
        ]],
        ['p', 'Copies made by others (screenshots, link previews on social networks, printed posters) are outside our control.'],
      ] },
      { h: 'Who else sees data', body: [
        ['ul', [
          '{{N:Hetzner}} Online (Germany): rents us servers and photo storage. The server and the photos are in Germany.',
          'Backups: we keep encrypted copies of the database with {{N:Hetzner}} in Finland, in a separate storage apart from the photos.',
          '{{N:Anthropic}} (USA): the automatic check of posts. It receives whether the pet is lost or found, the animal, the name, the description and the photos (made smaller, at most 10). It does not receive contact, place, chip number, manage link or IP address. It does not receive private messages. {{OC:anthropic}}',
          'The notification services of browsers ({{N:Google}}, {{N:Mozilla}}, {{N:Apple}}, {{N:Microsoft}}): the device address and encrypted content.',
          '{{N:Metoda}} ({{K:metoda.rs}}, Serbia): the email provider. Letters you send to {{EMAIL}} pass through its system.',
        ]],
        ['p', 'We use no advertising or analytics services of other companies. The map and fonts are on our own server.'],
      ] },
      { h: 'Transfer abroad', body: [
        ['p', '{{N:Anthropic}} is in the USA. The text and photos of a post go there for the automatic check. The USA is outside the European Union and outside Serbia. The contract party is {{N:Anthropic}}, PBC (USA). Its commercial terms include a data processing agreement ({{A:dpa|data processing addendum}}) with the European Union standard contractual clauses. It deletes what it receives within 30 days, and keeps it longer only for breaches of its usage policy or if the law requires it. {{OC:transfer}}'],
      ] },
      { h: 'Why we may handle the data', body: [
        ['ul', [
          'Posts and messages: the service you asked for.',
          'Alerts: your consent. You can withdraw it at any time by turning the bell off in the app.',
          'Protection against abuse (automatic check, reports, request limits): our legitimate interest in keeping the site safe and accurate.',
          'Statistics: our legitimate interest in improving the site. Only totals are kept.',
          'Backups: our legitimate interest in getting the site through a failure. {{OC:basis}}',
        ]],
      ] },
      { h: 'Automatic check of posts', body: [
        ['p', 'Every new or changed post goes through an automatic check. First simple rules apply (links, phone numbers, insulting and scam words), then an artificial intelligence program reads the text and photos.'],
        ['p', 'A post is shown at once, and the alert is sent only after the check approves the post. The check can hold a post (hide it until a person looks) or reject it. Nothing is approved without the check.'],
        ['p', 'If you disagree with a decision, write to {{EMAIL}}. A person will look at the post again.'],
      ] },
      { h: 'Your rights', body: [
        ['p', 'You have the right to see your data, correct it, delete it, restrict its use, object and take it with you (portability). You can withdraw consent at any time. Write to {{EMAIL}}.'],
        ['p', 'We have no accounts, so we do not know who you are. The manage link is enough to show that a post is yours. You can do most things yourself: editing, renewing and deleting a post work through that link, and alerts are turned off with the bell. If you have no link, send us the link of the public page of the post. We may ask for more proof that the post is yours. {{OC:proof}}'],
        ['p', 'If you think we have broken your rights, you can complain to: {{POV}}.'],
      ] },
      { h: 'If you do not give data', body: [
        ['p', 'Contact is optional. Without a place a post cannot be published. Without your permission we do not send alerts, and the site works without them.'],
      ] },
      { h: 'Under 15', body: [
        ['p', 'You can give consent on your own from the age of 15 (Article 16 of the Law on Personal Data Protection). Younger people should ask a parent or guardian before they turn alerts on. {{OC:age}}'],
      ] },
      { h: 'Changes', body: [
        ['p', 'When we change how we handle data, we change this page and the date of the last change. {{OC:authorities}}'],
      ] },
    ],
  },
  terms: {
    title: 'Terms of use | Gde je Mačker',
    desc: 'Rules for using Gde je Mačker: a free service, truthful posts, what you may not publish and how to report a post.',
    h1: 'Terms of use',
    summaryH: 'In short',
    summary: [
      'A free service. We cannot promise a pet will be found.',
      'Tell the truth. Publish only your own photos or photos you may use.',
      'No insults, scams or sale of animals. Do not publish other people\'s personal data.',
      'Never pay money in advance to someone who says they found a pet.',
    ],
    sections: [
      { h: 'About the service', body: [
        ['p', 'Gde je Mačker is a free map of lost and found dogs and cats in Serbia. The service is run by {{CTRL}}, {{EMAIL}}.'],
        ['p', 'The service is provided as it is. We do not promise that a pet will be found, that an alert will arrive or that the site will always work.'],
      ] },
      { h: 'What you may publish', body: [
        ['ul', [
          'Tell the truth. The place and time must be real.',
          'Publish only your own photos or photos you may use.',
          'Do not publish other people\'s personal data (phone, address, a photo of a person) without that person\'s consent.',
          'No insults, threats or hate speech.',
          'No scams or fake posts.',
          'No selling or giving away animals for money.',
        ]],
        ['p', 'You are responsible for what you publish.'],
        ['p', 'By publishing you give us the right to show your post on the site and in alerts while it is up. The text and photos stay yours. {{OC:licence}}'],
      ] },
      { h: 'Reporting and removal', body: [
        ['p', 'Anyone can report a post with the "Report this post" button. We can hide, reject or delete a post or a message, for example if it breaks these rules or if the automatic check holds it. If you disagree, write to {{EMAIL}}. A person will look again.'],
      ] },
      { h: 'Be careful', body: [
        ['p', '<strong>Never pay money in advance</strong> to someone who says they found your pet, whether for transport, a reward or a vet. Do not send identity documents. Meet in a public place.'],
      ] },
      { h: 'Responsibility', body: [
        ['p', 'We are not responsible for what users publish or for arrangements between users. As far as the law allows, we are not responsible for damage caused by using the site. {{OC:liability}}'],
      ] },
      { h: 'Age', body: [
        ['p', 'You can give consent on your own from the age of 15 (Article 16 of the Law on Personal Data Protection). Younger people should ask a parent or guardian. {{OC:age}}'],
      ] },
      { h: 'Personal data', body: [
        ['p', 'What we keep and for how long is written on the {{L:privacy|Privacy}} page.'],
      ] },
      { h: 'Governing law', body: [
        ['p', 'The law of the Republic of Serbia applies. {{OC:law}}'],
      ] },
      { h: 'Changes', body: [
        ['p', 'When we change the terms, we change this page and the date of the last change.'],
      ] },
    ],
  },
};

export const SOURCE = { 'sr-Latn': sr, en };
