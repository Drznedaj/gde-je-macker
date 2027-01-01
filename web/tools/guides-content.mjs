// Story 076: text of the guides (static pages under /vodici/). One entry per guide: add an entry here, add its paths to
// LEGAL-style config if it is linked from the app, run `node web/tools/gen-guides.mjs`, add the two <url> lines to
// web/sitemap.xml. The sr-Cyrl page is made from the Latin text by gen-guides.mjs (gen-legal.mjs toCyrillic).
// The fireworks text is the approved text, word for word (PM folder, guides/pobegao-od-vatrometa.md). Do not edit it
// without the owner's word.
//
// Inline markup inside the strings:
//   **bold**   [label](url)   {{K:text}} kept as written in the Cyrillic page (foreign names)
//   {{TEL:+381112764366|011 276 43 66}}   phone link   {{DATE}} the date in <time>
//   url {{MAP}} = the lost-pet form of the app in the page's script (/?new=lost&lang=...)
// Blocks: ['p', text] ['em', text] ['ol', [items]] ['ul', [items]]

export const SITE = 'https://gdejemacker.rs';
export const OG_IMAGE = `${SITE}/img/og-image.png`;

export const GUIDES = [
  {
    id: 'fireworks',
    paths: { 'sr-Latn': '/vodici/ljubimac-pobegao-od-vatrometa/', 'sr-Cyrl': '/vodici/ljubimac-pobegao-od-vatrometa/cirilica/' },
    updated: '2027-01-01',
    dateText: '1. januar 2027.',
    title: 'Ljubimac je pobegao od vatrometa ili petardi: šta da radite | Gde je Mačker',
    desc: 'Šta da radite prvi sat kad ljubimac pobegne od vatrometa: kako tražiti psa i mačku, koga pozvati, kako objaviti oglas i kako sprečiti da se ponovi.',
    h1: 'Ljubimac je pobegao od vatrometa ili petardi: šta da radite',
    intro: [
      ['p', 'Krenite u potragu odmah i počnite od kuće, dvorišta i najbližih komšija, jer se uplašen ljubimac često sakrije blizu. Ako ugledate psa, nemojte trčati za njim: sednite ili čučnite i pustite ga da priđe. Mačku tražite po skrovitim mestima u blizini i zovite je kada je napolju tiho.'],
    ],
    sections: [
      { h: 'Odmah: prvi sat', body: [
        ['ol', [
          '**Pretražite kuću i dvorište.** Pogledajte u ormare, iza zavesa, ispod kreveta, u podrum, garažu i šupu. Mačka ume da bude u kući dok je vi tražite napolju.',
          '**Krenite od mesta gde je ljubimac poslednji put viđen.** Pogledajte ispod parkiranih automobila i u žbunju. Zamolite komšije da provere garaže, podrume i šupe.',
          '**Neka neko ostane kod kuće**, za slučaj da se ljubimac sam vrati.',
        ]],
      ] },
      { h: 'Ako tražite psa', body: [
        ['ul', [
          '**Ne jurite ga.** Uplašen pas beži od svakoga ko trči za njim, ponekad i od vlasnika, i tako može da ode još dalje.',
          '**Ako ga vidite, sedite ili čučnite, okrenite se malo u stranu, nemojte ga gledati u oči i pustite ga da priđe.** Ako je uplašen, nemojte ga glasno dozivati.',
          'Zamolite i druge da ga ne jure i ne dozivaju, nego da vam jave gde su ga videli.',
          'Obiđite mesta koja poznaje: uobičajenu šetnju, park, kuću prijatelja.',
          'Ako ga viđaju na istom mestu, ostavite tamo hranu i vodu i dolazite u isto vreme.',
        ]],
      ] },
      { h: 'Ako tražite mačku', body: [
        ['ul', [
          '**Tražite blizu i temeljno.** U istraživanju o više od hiljadu nestalih mačaka, tri četvrtine pronađenih bile su na manje od 500 metara od mesta gde su nestale. Mačke koje žive samo u stanu obično su bile još bliže.',
          '**Zovite je rano ujutru i kasno uveče**, kada je tiho. Zastanite i slušajte.',
          '**Ostavite ispred vrata nešto poznatog mirisa**: njeno ćebe, vašu nošenu majicu, hranu jakog mirisa.',
          'Ponovo pitajte komšije posle dan-dva. Mačka može da ostane zatvorena u tuđoj garaži ili podrumu.',
        ]],
      ] },
      { h: 'Ako ga ne nađete brzo', body: [
        ['p', 'Ako ga niste našli posle prve potrage, neka što više ljudi u kraju zna da ga tražite.'],
        ['ul', [
          '**Pozovite veterinarske ordinacije u kraju.** Ko nađe ljubimca, često ga odvede kod veterinara da se proveri čip.',
          '**Pozovite veterinara koji je čipovao ljubimca** i proverite da li su vaše ime i broj telefona tačni.',
          '**Javite Veterini Beograd**: telefon **{{TEL:+381112764366|011 276 43 66}}, lokal 115**, radnim danima od 7.30 do 15.30, ili [obrazac na njihovom sajtu](https://www.veterinabeograd.rs/prijavite-nestanak-ljubimca). Pogledajte i njihovu stranicu [„Traže ih vlasnici“](https://www.veterinabeograd.rs/traze-ih-vlasnici), sa prijavama nestalih i nađenih životinja.',
          '**Objavite oglas** sa jasnom slikom, mestom i vremenom, na primer [ovde na mapi]({{MAP}}) i u grupama za vaš kraj.',
          '**Zalepite plakate** u ulazima, prodavnicama i kod veterinara.',
        ]],
        ['p', 'Ako tražite uplašenog psa, napišite u oglasu i na plakatu: „Ne jurite ga i ne dozivajte ga, samo javite gde ste ga videli.“'],
        ['p', 'Van Beograda pozovite veterinarsku ili komunalnu službu svoje opštine.'],
      ] },
      { h: 'Ne odustajte posle prve noći', body: [
        ['p', 'U istom istraživanju, otprilike svaka treća mačka nađena je živa u prvih sedam dana, a polovina u prvih mesec dana. Tražite ponovo na istim mestima i osvežite oglas kada neko javi da je video ljubimca.'],
        ['p', '**Pazite na prevare.** U oglasu izostavite jedan prepoznatljiv detalj. Ako neko tvrdi da je ljubimac kod njega, zamolite ga da opiše taj detalj i pošalje novu sliku. Ne šaljite novac unapred.'],
      ] },
      { h: 'Kada se vrati kući', body: [
        ['p', 'Ako je povređen, hramlje, teško diše ili neće da jede, odvedite ga kod veterinara. Na oglasu označite da je pronađen, da ljudi znaju da mogu da prestanu da traže.'],
      ] },
      { h: 'Da se ne ponovi: pre sledećeg vatrometa', body: [
        ['p', 'Najglasnije noći su doček Nove godine i **Srpska nova godina, u noći između 13. i 14. januara**.'],
        ['ul', [
          'Psa prošetajte dok je još dan. Uveče ga izvodite samo na povocu.',
          'Mačku držite u kući od popodneva i zatvorite vratanca za mačke.',
          'Zatvorite prozore i vrata, navucite zavese i pustite radio ili televizor.',
          'Napravite skrovište, na primer kutiju ili sto prekriven ćebetom. Nemojte zaključavati ljubimca u njega.',
          'Pazite na ulazna vrata kada dolaze gosti.',
          'Stavite ogrlicu sa brojem telefona. Za mačke je bezbedna ona koja se sama otkopča kada zapne.',
          'Proverite podatke uz čip i imajte spremnu jasnu, noviju sliku.',
          'Ako se ljubimac mnogo plaši, pozovite veterinara nekoliko dana ranije. Ne dajte mu lekove za ljude.',
        ]],
        ['em', 'Ovaj tekst ne zamenjuje savet veterinara. Poslednja izmena: {{DATE}}'],
      ] },
      { h: 'Izvori', body: [
        ['ul', [
          '[Huang i saradnici, 2018: kako se traže i gde se nalaze nestale mačke](https://pmc.ncbi.nlm.nih.gov/articles/PMC5789300/)',
          '[{{K:Cats Protection}}: nestala mačka](https://www.cats.org.uk/help-and-advice/lost-found-and-feral-cats/lost-a-cat)',
          '[{{K:Humane World for Animals}}: kako pronaći izgubljenog psa](https://www.humaneworld.org/en/resources/what-do-if-you-lose-your-pet)',
          'Ket Olbreht, stručnjakinja za potragu za ljubimcima: [nestali ljubimci](https://www.maddiesfund.org/what-you-dont-know-about-lost-pets-can-hurt-them.htm) i [zašto ne dozivati uplašenog psa](https://katalbrecht.substack.com/p/do-not-call-a-loose-stray-dog)',
          '{{K:Battersea}}: [psi i vatromet](https://www.battersea.org.uk/pet-advice/dog-advice/dogs-and-fireworks), [mačke i vatromet](https://www.battersea.org.uk/pet-advice/cat-advice/cats-and-fireworks)',
          '[Veterina Beograd: prijava nestanka](https://www.veterinabeograd.rs/prijavite-nestanak-ljubimca)',
        ]],
      ] },
    ],
  },
];

// Page furniture in sr-Latn (the Cyrillic page is made from it).
export const UI = {
  brand: 'Gde je Mačker', home: 'Nazad na mapu', privacy: 'Privatnost', langNav: 'Izbor pisma',
  langLabels: { 'sr-Latn': 'Latinica', 'sr-Cyrl': 'Ćirilica' },
};
