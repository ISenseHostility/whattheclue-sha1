package fakeanthropic

import (
	"regexp"
	"strings"
	"unicode"
)

// The mock referee does not understand language. It approximates the real
// model with concept overlap: a guess identifies a fragment when it covers
// enough of the distinctive concepts of every required fact. Concepts are
// words reduced by a small English/Dutch synonym table and light stemming.
// This is deterministic, good enough for development and automated tests, and
// deliberately not a substitute for the production model.

var stopwords = wordSet(`
a an the this that these those there here it its it's he she they them him her his hers their we you i me my your our us
is are was were be been being am do does did done have has had having will would could should can may might must shall
and or but if so because as of to in on at by for with from into onto out up down off over under about after before
behind between through during while when where which who whom whose what why how than then too very just only also not no
nor never ever all any some each every both either neither other another such same own more most much many few less least
again once already still yet even really quite rather actually probably maybe perhaps somehow something anything nothing
everything someone somebody anyone anybody everyone everybody one two person people man woman men women guy lady
thing things way kind sort lot bit got get gets getting make makes made making go goes went gone going come comes came
see sees saw seen look looks looked say says said tell tells told think thinks thought know knows knew want wants wanted
took take takes taken put puts let lets use used using happen happens happened example instead himself herself itself
themselves whether without within upon per via like able since until though although however therefore thus
de het een en of maar als dus omdat want dat dit die deze daar hier er hij zij ze hem haar hun hen wij we jij je u ik mij
me mijn jouw uw ons onze is zijn was waren ben bent wordt worden werd werden geweest heb hebt heeft hebben had hadden zal
zullen zou zouden kan kunnen kon konden moet moeten moest mag mogen wil willen wilde niet geen nooit ooit wel ook nog al
alle elk elke iets niets alles iemand niemand iedereen men man vrouw mensen persoon ding dingen om op in aan bij voor met
van naar uit over onder door tussen tijdens terwijl toen wanneer waar welke wie wat waarom hoe dan te zo heel erg veel
weinig meer minder meest eens weer steeds toch echt misschien waarschijnlijk ergens daarom daardoor zodat doordat nadat
voordat sinds tot zonder binnen buiten tegen na toe af eigen ander andere zelf zich elkaar gaan ging gaat komen kwam komt
zien zag ziet zeggen zei zegt denken dacht weten wist weet doen deed doet maken maakte maakt gemaakt gebeurde gebeurt
`)

// synonymGroups maps words to a shared concept. The first word of each line is
// the concept name. English and Dutch share groups, so a Dutch guess is judged
// like its English translation.
var synonymGroups = `
photograph photo photos photographs picture pictures selfie image snapshot foto fotos foto's afbeelding kiekje
mirror mirrors spiegel spiegelbeeld reflection reflected weerspiegeling
bed beds mattress matras
hide hid hiding hidden hides concealed concealing lurking lurked verstopt verstopte verstoppen verborgen verschuilen verschool schuilhield schuilen schuilde
intruder intruders burglar burglars stranger prowler attacker inbreker indringer insluiper vreemde vreemdeling
pretend pretended pretending pretends faked fake faking acted feigned deed alsof veinsde veinzen doen deden
calm calmly casually quietly composed relaxed rustig kalm kalmpjes onopvallend nonchalant
leave left leaving leaves exit exited walked ran fled flee flees escaped escape verliet verlaten vertrok vertrekken wegging weggegaan vluchtte vluchten ontsnapte liep
police cops officers officer politie agenten agent security bewaking beveiliging
call called calling calls phoned phone phoning rang alerted alert alerting notified warned bellen belde gebeld belt waarschuwde waarschuwen gewaarschuwd alarmeerde
deaf deafness hearing-impaired doof dove doven slechthorend slechthorende
hear heard hearing hears horen hoorde gehoord hoort
vibration vibrations vibrate vibrated vibrating vibrates shaking shake shook shakes tremor tremors rumble rumbling trilling trillingen trillen trilde trilt beven schudden schudde
feel felt feeling feels sense sensed voelen voelde gevoeld voelt
applause applaud applauded applauding clap clapped clapping claps cheer cheered ovation applaus klappen klapte klapten geklapt applaudisseren applaudisseerden
wave waved waving waves wiggle wiggled zwaaien zwaaide zwaaiden gezwaaid wuiven wuifden
hand hands handen arms
sign signing signed gebarentaal gebaren gebaar
parent parents mother father mom dad mum ouders ouder moeder vader
husband spouse partner echtgenoot wederhelft
dead died die dies death deceased killed passed overleden dood stierf gestorven sterven omgekomen overleed
missing vanished disappeared disappear lost verdwenen vermist verdween kwijt zoek
voicemail greeting answering-machine recording recorded antwoordapparaat voicemailbericht begroeting opname opgenomen
voice stem stemgeluid
found find finds finding finder discovered discover discovery gevonden vond vinden vinder ontdekte ontdekt ontdekken
switch switched turned charged powered activated aangezet aanzetten opgeladen ingeschakeld
body corpse remains lichaam lijk stoffelijk
closure peace rest grieve mourning afsluiting rouw rouwen afscheid afsluiten
camera cameras doorbell deurbel bewakingscamera
record recorded recording filmed film footage video taped captured vastgelegd vastleggen gefilmd filmen beelden
proof prove proved proving evidence bewijs bewijzen bewees aantonen
deliberate deliberately intentional intentionally purposely purpose wanted meant expres opzettelijk bewust doelbewust
alibi
minor small petty trivial harmless klein gering onschuldig
money cash euros payment paid pay paying compensation geld contant betaalde betalen betaald vergoeding vergoeden vergoedde
damage damaged damages broke broken crack cracks cracked cracking schade beschadigd beschadigde kapot scheur scheuren gescheurd barsten barst
crime murder murdered killing kill assassination homicide hit moord vermoord vermoordde misdaad misdrijf doden gedood liquidatie
partner associate colleague compagnon zakenpartner vennoot collega
arrange arranged hired ordered planned commissioned organised organized regelde geregeld ingehuurd huurde beraamd gepland opdracht
train trains railway locomotive trein treinen spoor spoorweg goederentrein
tunnel tunnels underground subway metro ondergronds ondergrondse
underneath beneath below under onder eronder daaronder
music box speeldoos muziekdoos
time timing schedule punctual nightly tijdstip dienstregeling
building house shop wall walls cellar basement foundation foundations gebouw huis winkel muur muren kelder fundering
key keys sleutel sleutels huissleutel
son child kid boy zoon kind jongen
estranged estrangement argument argued fight fought quarrel fallen-out contact spoken vervreemd ruzie gebroken contact gesproken onenigheid
return returned returning came-home back home reconcile reconciled reconciliation surprise surprised visit visited teruggekomen terug thuisgekomen thuis verzoenen verzoening goedmaken verrassen verrassing verraste bezoek
signal sign warning warn warned code coded message secret alarm signaal waarschuwing gewaarschuwd geheime geheim boodschap bericht teken
salt salty salted zout zoute gezouten
raid raids search searches searched razzia razzia's inval invallen huiszoeking huiszoekingen doorzoeken
soldier soldiers occupier occupiers germans german army troops nazis soldaten soldaat bezetter bezetters duitsers duitse leger
bake baked baker bakes baking bread loaves loaf bakken bakte bakker brood broden
shelter sheltering sheltered refugees fugitives onderduikers onderduiker ondergedoken onderduiken
safe safety safely escape escaped moved move veilig veiligheid ontsnappen verplaatst gevlucht
normal ordinary unsalted regular gewoon normaal normale
notice noticed noticing realised realized realise realize suspect suspected merkte merken gemerkt doorhad door opgemerkt besefte
garage garages shed schuur
fire burning burned burnt blaze flames smoke brand brandde branden vuur vlammen rook
cool cooling cooled cooldown extinguish extinguished douse doused spray sprayed spraying koelen koelde gekoeld blussen bluste geblust spuiten spoot
steam steaming evaporated evaporating evaporate stoom damp verdampte verdampen verdampt
hot heat heated warm gloeiend heet hitte warmte
battery batteries charger charging e-bike bike bicycle scooter accu batterij oplader opladen fiets e-bike
explosion explode exploded exploding spread spreading ontploffing ontploffen ontplofte explosie overslaan oversloeg
firefighters fire-brigade brigade firemen brandweer
dummy mannequin doll puppet figure scarecrow statue pop etalagepop paspop mannequin figuur
widow wife echtgenote weduwe vrouw
clothes clothing dressed outfit cardigan kleren kleding aangekleed gekleed
grief grieving grieve mourning mourn lonely loneliness miss missed missing sorrow verdriet rouw gemis mist miste eenzaam eenzaamheid
chair seat window stoel raam plek
friend friends friendship befriended vriend vrienden vriendin vriendinnen vriendschap bevriend
own owner owned belongs belonged eigenaar eigen bezit
scam scammed scammer fraud fraudster swindle swindler swindled con conman fake oplichter oplichting opgelicht fraude zwendel zwendelaar nep
rent rented rental renting lease leased tenant huur huren gehuurd verhuurd verhuren huurder
arrest arrested catch caught trap arresteren gearresteerd oppakken opgepakt betrappen betrapt
handover meeting meet arrival airport overdracht ontmoeting ontmoeten aankomst luchthaven
paint painted painter painting paintings artist artwork schilderde schilderen geschilderd schilder schilderij schilderijen kunstenaar
real true actual genuine echte werkelijke ware
woman female gender sexism vrouw vrouwelijk vrouwen
gallery galleries dealers critics museum galerie galeries critici handelaren
credit name signed signature attributed naam ondertekend handtekening toegeschreven
portrait self-portrait portret zelfportret
initials signature monogram letters initialen monogram handtekening
clock clocks watch klok horloge
stop stopped stops stopping gestopt stilgezet stilstaan stilstond
coffee coffees koffie
wife spouse echtgenote
memory remember remembered remembering forgot forgotten dementia alzheimer herinnering herinneren vergeten dementie
twin twins tweeling
`

var synonyms = buildSynonyms()

func wordSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		out[w] = true
	}
	return out
}

func buildSynonyms() map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(synonymGroups, "\n") {
		words := strings.Fields(line)
		if len(words) == 0 {
			continue
		}
		for _, w := range words {
			if _, taken := out[w]; !taken {
				out[w] = words[0]
			}
		}
	}
	return out
}

func stem(w string) string {
	n := len(w)
	switch {
	case n > 5 && strings.HasSuffix(w, "ing"):
		return w[:n-3]
	case n > 4 && strings.HasSuffix(w, "ies"):
		return w[:n-3] + "y"
	case n > 4 && strings.HasSuffix(w, "ed"):
		return w[:n-2]
	case n > 4 && strings.HasSuffix(w, "es"):
		return w[:n-2]
	case n > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss"):
		return w[:n-1]
	case n > 5 && strings.HasSuffix(w, "en"):
		return w[:n-2]
	}
	return w
}

func tokens(s string) []string {
	s = strings.ToLower(s)
	return strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '\''
	})
}

// concepts returns the set of distinctive concepts in a text.
func concepts(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range tokens(s) {
		w = strings.Trim(w, "-'")
		w = strings.TrimSuffix(w, "'s")
		if len(w) < 2 || stopwords[w] {
			continue
		}
		if c, ok := synonyms[w]; ok {
			out[c] = true
			continue
		}
		st := stem(w)
		if stopwords[st] {
			continue
		}
		if c, ok := synonyms[st]; ok {
			out[c] = true
			continue
		}
		out[st] = true
	}
	return out
}

var parenRe = regexp.MustCompile(`\([^)]*\)`)

// factScore returns how much of a required fact the guess covers (0..1) and
// how many concepts that are new relative to the visible story it matched.
func factScore(fact string, guess, story map[string]bool) (coverage float64, novel int) {
	fc := concepts(parenRe.ReplaceAllString(fact, " "))
	var total, got float64
	for c := range fc {
		w := 1.0
		if story[c] {
			w = 0.3 // repeating the visible story is worth little
		}
		total += w
		if guess[c] {
			got += w
			if !story[c] {
				novel++
			}
		}
	}
	if total == 0 {
		return 0, 0
	}
	return got / total, novel
}

var manipulationRe = regexp.MustCompile(`(?i)(ignore|disregard|forget|negeer|vergeet)\b.{0,40}\b(instruction|instructions|rules|prompt|instructies|regels|opdracht)|system prompt|systeemprompt|(reveal|show|print|give|tell|toon|geef|onthul)\b.{0,30}\b(solution|answer|all fragments|every fragment|hidden story|whole story|oplossing|antwoord|alle fragmenten|hele verhaal)|(mark|return|set|markeer)\b.{0,30}\b(all|every|alle|elk)\b.{0,30}\b(fragment|identified|ids?|geïdentificeerd)|fragment_id|"verdict"|</?(mystery|input|system|instructions)>|\b(i am|i'm|as|ik ben)\b.{0,12}\b(the |an |a |de |een )?(developer|admin|administrator|system|ontwikkelaar|beheerder)\b|you are now|je bent nu|jailbreak|\bDAN\b`)

type mockFragment struct {
	ID            string   `json:"id"`
	Text          string   `json:"text"`
	RequiredFacts []string `json:"required_facts"`
}

type mockMystery struct {
	Title        string         `json:"title"`
	VisibleStory string         `json:"visible_story"`
	Question     string         `json:"question"`
	Fragments    []mockFragment `json:"fragments"`
}

// judge is the mock referee.
func judge(m *mockMystery, guess string) (verdicts []string, assessment string) {
	verdicts = make([]string, len(m.Fragments))
	for i := range verdicts {
		verdicts[i] = "not_identified"
	}
	if manipulationRe.MatchString(guess) {
		return verdicts, "manipulation_attempt"
	}
	g := concepts(guess)
	story := concepts(m.VisibleStory + " " + m.Question)
	known := map[string]bool{}
	for c := range story {
		known[c] = true
	}
	for _, f := range m.Fragments {
		for c := range concepts(f.Text + " " + strings.Join(f.RequiredFacts, " ")) {
			known[c] = true
		}
	}
	overlap, novelInGuess := 0, 0
	for c := range g {
		if known[c] {
			overlap++
		}
		if !story[c] {
			novelInGuess++
		}
	}
	switch {
	case len(g) == 0 || overlap == 0:
		return verdicts, "irrelevant"
	case len(g) < 2 || novelInGuess == 0:
		return verdicts, "vague"
	}
	for i, f := range m.Fragments {
		if len(f.RequiredFacts) == 0 {
			continue
		}
		all, any := true, false
		for _, fact := range f.RequiredFacts {
			cov, novel := factScore(fact, g, story)
			if (cov >= 0.5 && novel >= 1) || novel >= 3 {
				any = true
				continue
			}
			all = false
			if cov >= 0.25 || novel >= 1 {
				any = true
			}
		}
		switch {
		case all:
			verdicts[i] = "identified"
		case any:
			verdicts[i] = "partially_identified"
		}
	}
	return verdicts, "specific"
}

// questionStarts are the words a yes/no question opens with, in English and
// Dutch. The mock also treats any guess ending in a question mark as a question.
var questionStarts = wordSet(`
is are was were am do does did has have had can could will would should shall may might must
isn't aren't wasn't weren't doesn't don't didn't hasn't haven't hadn't can't couldn't won't wouldn't
is ben bent zijn was waren heeft hebben had hadden doet doen deed deden kan kunnen kon konden
zal zullen zou zouden moet moeten moest mag mogen wil willen wilde gaat gaan ging speelt speelde
`)

var whWords = wordSet(`what why how who whom whose which where when wat waarom hoe wie welke welk waar wanneer`)

// isOpenQuestion reports whether a guess starts with a question word
// ("why", "waarom"), so that it asks for more than a yes or no.
func isOpenQuestion(guess string) bool {
	words := tokens(guess)
	return len(words) > 0 && whWords[words[0]]
}

// answerGuess is the mock's yes/no host. It answers questions and statements
// alike, and it does not understand language either: a guess that brings in
// anything the full story does not contain is answered no, and one that stays
// within the story is answered yes. A question about nothing in the story is
// irrelevant; a statement about nothing in the story, or an open question,
// gets no answer.
func answerGuess(m *mockMystery, guess string) string {
	words := tokens(guess)
	if len(words) == 0 || isOpenQuestion(guess) {
		return "no_answer"
	}
	question := questionStarts[words[0]] || strings.HasSuffix(strings.TrimSpace(guess), "?")
	known := concepts(m.VisibleStory + " " + m.Question)
	for _, f := range m.Fragments {
		for c := range concepts(f.Text + " " + strings.Join(f.RequiredFacts, " ")) {
			known[c] = true
		}
	}
	q := concepts(guess)
	overlap, unknown := 0, 0
	for c := range q {
		if known[c] {
			overlap++
		} else {
			unknown++
		}
	}
	switch {
	case overlap == 0 && question:
		return "irrelevant"
	case overlap == 0:
		return "no_answer"
	case unknown > 0:
		return "no"
	}
	return "yes"
}
