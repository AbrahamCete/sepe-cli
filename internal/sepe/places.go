package sepe

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// ccaaAliases maps folded names that SEPE does not publish to its exact CCAA label.
// Spellings that differ only in case, accents, or word order need no entry.
var ccaaAliases = map[string]string{
	"andalusia":                         "Andalucía",
	"arago":                             "Aragón",
	"asturies":                          "Asturias, Principado de",
	"baleares":                          "Balears, Illes",
	"islas baleares":                    "Balears, Illes",
	"illes baleares":                    "Balears, Illes",
	"comunidad de las islas baleares":   "Balears, Illes",
	"islas canarias":                    "Canarias",
	"castilla leon":                     "Castilla y León",
	"castilla y la mancha":              "Castilla - La Mancha",
	"catalunya":                         "Cataluña",
	"comunidad valenciana":              "Comunitat Valenciana",
	"comunidad de valencia":             "Comunitat Valenciana",
	"pais valenciano":                   "Comunitat Valenciana",
	"pais valencia":                     "Comunitat Valenciana",
	"galiza":                            "Galicia",
	"comunidad autonoma de madrid":      "Madrid, Comunidad de",
	"comunidad de murcia":               "Murcia, Región de",
	"comunidad de navarra":              "Navarra, Comunidad Foral de",
	"nafarroa":                          "Navarra, Comunidad Foral de",
	"euskadi":                           "País Vasco",
	"comunidad autonoma vasca":          "País Vasco",
	"comunidad autonoma del pais vasco": "País Vasco",
	"comunidad de la rioja":             "Rioja, La",
	"ciudad autonoma de ceuta":          "Ceuta",
	"ciudad autonoma de melilla":        "Melilla",
}

// provinceAliases maps folded names that SEPE does not publish to its exact province
// label. A community made of one province is also found through ccaaAliases.
var provinceAliases = map[string]string{
	"alacant alicante":      "Alicante/Alacant",
	"alava araba":           "Araba/Álava",
	"baleares":              "Balears, Illes",
	"islas baleares":        "Balears, Illes",
	"vizcaya":               "Bizkaia",
	"bizkaia vizcaya":       "Bizkaia",
	"vizcaya bizkaia":       "Bizkaia",
	"castello castellon":    "Castellón/Castelló",
	"castellon de la plana": "Castellón/Castelló",
	"la coruna":             "Coruña, A",
	"guipuzcoa":             "Gipuzkoa",
	"gipuzkoa guipuzcoa":    "Gipuzkoa",
	"guipuzcoa gipuzkoa":    "Gipuzkoa",
	"gerona":                "Girona",
	"lerida":                "Lleida",
	"nafarroa":              "Navarra",
	"orense":                "Ourense",
}

// municipalityAlias lists folded names that identify one municipality.
type municipalityAlias struct {
	code      string // INE code, stable across the yearly files
	published string // label in the 2026 file
	names     []string
}

// municipalityAliases covers well-known names that differ from the published label, plus
// halves of bilingual labels that are also part of another municipality's name (such as
// "Elche" and "Elche de la Sierra"). A name that is itself the full label of a different
// municipality ("La Guardia", "Castelló") must not be added.
var municipalityAliases = []municipalityAlias{
	{"01059", "Vitoria-Gasteiz", []string{"vitoria", "gasteiz"}},
	{"03009", "Alcoy/Alcoi", []string{"alcoy", "alcoi"}},
	{"03014", "Alicante/Alacant", []string{"alicante", "alacant", "alacant alicante"}},
	{"03059", "Crevillent", []string{"crevillente"}},
	{"03063", "Dénia", []string{"denia"}},
	{"03065", "Elche/Elx", []string{"elche", "elx", "elx elche"}},
	{"03082", "Jávea/Xàbia", []string{"javea", "xabia"}},
	{"03090", "Mutxamel", []string{"muchamiel"}},
	{"03104", "Petrer", []string{"petrel"}},
	{"03139", "Villajoyosa/Vila Joiosa, la", []string{"villajoyosa", "la vila joiosa"}},
	{"07015", "Ciutadella de Menorca", []string{"ciudadela", "ciudadela de menorca"}},
	{"07026", "Eivissa", []string{"ibiza"}},
	{"07032", "Maó", []string{"mahon", "mao mahon"}},
	{"07044", "Pobla, Sa", []string{"sa pobla"}},
	{"08077", "Esplugues de Llobregat", []string{"esplugas de llobregat"}},
	{"08101", "Hospitalet de Llobregat, L'", []string{"hospitalet", "el hospitalet", "el hospitalet de llobregat", "hospitalet del llobregat"}},
	{"08194", "Sant Adrià de Besòs", []string{"san adrian de besos"}},
	{"08200", "Sant Boi de Llobregat", []string{"san baudilio de llobregat", "san boi de llobregat"}},
	{"08205", "Sant Cugat del Vallès", []string{"san cugat", "sant cugat", "san cugat del valles"}},
	{"08211", "Sant Feliu de Llobregat", []string{"san feliu de llobregat"}},
	{"08245", "Santa Coloma de Gramenet", []string{"santa coloma de gramanet"}},
	{"08266", "Cerdanyola del Vallès", []string{"sardanola", "sardanyola"}},
	{"08279", "Terrassa", []string{"tarrasa"}},
	{"08305", "Vilafranca del Penedès", []string{"villafranca del panades", "villafranca del penedes"}},
	{"08307", "Vilanova i la Geltrú", []string{"villanueva y geltru", "villanueva y la geltru"}},
	{"12028", "Benicasim/Benicàssim", []string{"benicasim", "benicassim"}},
	{"12032", "Borriana/Burriana", []string{"burriana"}},
	{"12040", "Castellón de la Plana/Castelló de la Plana", []string{"castellon", "castellon de la plana", "castello de la plana"}},
	{"12126", "Vall d'Uixó, la", []string{"vall de uxo", "la vall de uxo", "vall d uxo"}},
	{"12135", "Vila-real", []string{"villarreal"}},
	{"12138", "Vinaròs", []string{"vinaroz"}},
	{"15005", "Arteixo", []string{"arteijo"}},
	{"15030", "Coruña, A", []string{"la coruna"}},
	{"15036", "Ferrol", []string{"el ferrol", "el ferrol del caudillo"}},
	{"15046", "Melide", []string{"mellid"}},
	{"15069", "Pontedeume", []string{"puentedeume"}},
	{"15073", "Ribeira", []string{"riveira", "santa eugenia de ribeira"}},
	{"17066", "Figueres", []string{"figueras"}},
	{"17079", "Girona", []string{"gerona"}},
	{"20036", "Hondarribia", []string{"fuenterrabia"}},
	{"20055", "Arrasate/Mondragón", []string{"mondragon", "arrasate"}},
	{"20067", "Errenteria", []string{"renteria"}},
	{"20069", "Donostia/San Sebastián", []string{"san sebastian", "donostia", "donostia san sebastian", "san sebastian donostia"}},
	{"20079", "Zarautz", []string{"zarauz"}},
	{"25120", "Lleida", []string{"lerida"}},
	{"31097", "Estella-Lizarra", []string{"estella", "lizarra"}},
	{"31201", "Pamplona/Iruña", []string{"pamplona", "iruna", "irunea", "iruna pamplona"}},
	{"32009", "Barco de Valdeorras, O", []string{"el barco de valdeorras"}},
	{"32019", "Carballiño, O", []string{"carballino"}},
	{"32032", "Xinzo de Limia", []string{"ginzo de limia"}},
	{"32054", "Ourense", []string{"orense"}},
	{"33024", "Gijón", []string{"xixon"}},
	{"33044", "Oviedo", []string{"uvieu"}},
	{"36017", "Estrada, A", []string{"la estrada"}},
	{"36022", "Grove, O", []string{"el grove"}},
	{"36042", "Ponteareas", []string{"puenteareas"}},
	{"36051", "Sanxenxo", []string{"sangenjo"}},
	{"36055", "Tui", []string{"tuy"}},
	{"36060", "Vilagarcía de Arousa", []string{"villagarcia de arosa"}},
	{"46017", "Alzira", []string{"alcira"}},
	{"46078", "Burjassot", []string{"burjasot"}},
	{"46083", "Carcaixent", []string{"carcagente"}},
	{"46102", "Quart de Poblet", []string{"cuart de poblet"}},
	{"46110", "Xirivella", []string{"chirivella"}},
	{"46131", "Gandia", []string{"gandia"}},
	{"46145", "Xàtiva", []string{"jativa"}},
	{"46147", "Llíria", []string{"liria"}},
	{"46184", "Ontinyent", []string{"onteniente"}},
	{"46207", "Rafelbunyol", []string{"rafelbunol"}},
	{"46220", "Sagunto/Sagunt", []string{"sagunto", "sagunt", "sagunt sagunto"}},
	{"46244", "Torrent", []string{"torrente"}},
	{"46256", "Vilamarxant", []string{"villamarchante"}},
	{"48013", "Barakaldo", []string{"baracaldo"}},
	{"48020", "Bilbao", []string{"bilbo"}},
	{"48044", "Getxo", []string{"guecho"}},
	{"48046", "Gernika-Lumo", []string{"guernica", "guernica y luno"}},
	{"48054", "Leioa", []string{"lejona"}},
	{"48082", "Santurtzi", []string{"santurce"}},
}

var municipalityAliasIndex = func() map[string]*municipalityAlias {
	index := make(map[string]*municipalityAlias)
	for i := range municipalityAliases {
		for _, name := range municipalityAliases[i].names {
			index[name] = &municipalityAliases[i]
		}
	}
	return index
}()

// maxListedMunicipalities bounds the municipalities named in one warning.
const maxListedMunicipalities = 15

// placeFindings records, over a whole yearly file, which place filters name a real place.
// The month filter does not affect whether a place is known.
type placeFindings struct {
	municipality, province, ccaa bool
	provinceNamesCCAA            bool // the provincia text names a community
	ccaaNamesProvince            bool // the ccaa text names a province

	matched map[string]string // municipality code -> label, over all matching rows
	skipped map[string]string // municipalities left out because the name is an alias
}

func newPlaceFindings() placeFindings {
	return placeFindings{matched: map[string]string{}, skipped: map[string]string{}}
}

// observe updates the findings with one row and reports whether the row matches nf.
func (p *placeFindings) observe(nf *normalizedFilter, r *tableRow) bool {
	muni := nf.muni.match(r.municipalityCode, r.municipalityName)
	prov := nf.prov.match(r)
	ccaa := nf.ccaaM.match(r.ccaaCode, r.ccaaName)
	p.municipality = p.municipality || muni
	p.province = p.province || prov
	p.ccaa = p.ccaa || ccaa
	if !p.province && !p.provinceNamesCCAA {
		p.provinceNamesCCAA = nf.prov.community.matchPlaceName(r.ccaaName)
	}
	if !p.ccaa && !p.ccaaNamesProvince {
		p.ccaaNamesProvince = nf.ccaaAsProvince.matchPlaceName(r.provinceName)
	}
	if !prov || !ccaa || !nf.month.matches(r.monthCode) {
		return false
	}
	if nf.muni != nil {
		if muni {
			addMunicipality(p.matched, r)
		} else if nf.muni.aliasCode != 0 && nf.muni.matchName(r.municipalityName) {
			addMunicipality(p.skipped, r)
		}
	}
	return muni
}

func addMunicipality(set map[string]string, r *tableRow) {
	if _, ok := set[r.municipalityCode]; !ok {
		// Cloned so that the set does not keep whole decoded lines alive.
		set[strings.Clone(r.municipalityCode)] = strings.Clone(r.municipalityName)
	}
}

// unknownPlaceError rejects a provincia or ccaa that names no place in the file.
func (p *placeFindings) unknownPlaceError(nf *normalizedFilter) error {
	var problems []string
	if !p.province {
		msg := fmt.Sprintf("unknown provincia %q: no province in the SEPE %d file matches it", nf.provincia, nf.year)
		if p.provinceNamesCCAA {
			msg += "; it names an Autonomous Community, so use ccaa instead"
		} else {
			msg += "; check the spelling or use the province code (1-52)"
		}
		problems = append(problems, msg)
	}
	if !p.ccaa {
		msg := fmt.Sprintf("unknown ccaa %q: no Autonomous Community in the SEPE %d file matches it", nf.ccaa, nf.year)
		if p.ccaaNamesProvince {
			msg += "; it names a province, so use provincia instead"
		} else {
			msg += "; check the spelling or use the community code (1-19)"
		}
		problems = append(problems, msg)
	}
	if len(problems) == 0 {
		return nil
	}
	return &ValidationError{Message: strings.Join(problems, ". ")}
}

// municipalityWarnings explains an unknown, reinterpreted, or ambiguous municipio filter.
func (p *placeFindings) municipalityWarnings(nf *normalizedFilter) []string {
	if nf.muni == nil {
		return nil
	}
	if !p.municipality {
		return []string{fmt.Sprintf("Unknown municipio %q: no municipality in the SEPE %d file matches it, so the empty result does not mean zero; check the spelling or use the 5-digit INE code.", nf.municipio, nf.year)}
	}
	var out []string
	if len(p.skipped) > 0 {
		out = append(out, fmt.Sprintf("%q was read as %s (%05d); not included: %s. Use the municipality code or full name to query another one.", nf.municipio, nf.muni.aliasName, nf.muni.aliasCode, listMunicipalities(p.skipped)))
	}
	if len(p.matched) > 1 {
		out = append(out, fmt.Sprintf("%q matches %d different municipalities: %s. Do not add their rows together as if they were one; use the municipality code to select one.", nf.municipio, len(p.matched), listMunicipalities(p.matched)))
	}
	return out
}

func listMunicipalities(set map[string]string) string {
	codes := slices.Sorted(maps.Keys(set))
	rest := 0
	if len(codes) > maxListedMunicipalities {
		rest = len(codes) - maxListedMunicipalities
		codes = codes[:maxListedMunicipalities]
	}
	labels := make([]string, len(codes))
	for i, code := range codes {
		labels[i] = fmt.Sprintf("%s (%s)", set[code], code)
	}
	out := strings.Join(labels, ", ")
	if rest > 0 {
		out += fmt.Sprintf(", and %d more", rest)
	}
	return out
}
