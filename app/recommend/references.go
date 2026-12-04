package recommend

import (
	"strconv"
	"strings"
)

// Reference is one numbered citation. Numbers are stable: rules and the help page refer to them.
type Reference struct {
	N        int    `json:"n"`
	Citation string `json:"citation"`
}

// References are the papers the rules are derived from, and the data the focus page uses.
var References = []Reference{
	{1, "Helms ER, Aragon AA, Fitschen PJ. Evidence-based recommendations for natural bodybuilding contest preparation: nutrition and supplementation. J Int Soc Sports Nutr 2014;11:20."},
	{2, "Garthe I et al. Effect of two different weight-loss rates on body composition and strength and power-related performance in elite athletes. Int J Sport Nutr Exerc Metab 2011;21(2):97–104."},
	{3, "Ruiz-Castellano C et al. Achieving an optimal fat loss phase in resistance-trained athletes: a narrative review. Nutrients 2021;13(9):3255."},
	{4, "Hooper SL, Mackinnon LT. Monitoring overtraining in athletes: recommendations. Sports Med 1995;20(5):321–327."},
	{5, "Hall KD et al. Quantification of the effect of energy imbalance on bodyweight. Lancet 2011;378(9793):826–837."},
	{6, "Morton RW et al. A systematic review, meta-analysis and meta-regression of the effect of protein supplementation on resistance training-induced gains in muscle mass and strength. Br J Sports Med 2018;52(6):376–384."},
	{7, "Longland TM et al. Higher compared with lower dietary protein during an energy deficit combined with intense exercise promotes greater lean mass gain and fat mass loss. Am J Clin Nutr 2016;103(3):738–746."},
	{8, "Murphy C, Koehler K. Energy deficiency impairs resistance training gains in lean mass but not strength: a meta-analysis and meta-regression. Scand J Med Sci Sports 2022;32(1):125–137."},
	{9, "Byrne NM et al. Intermittent energy restriction improves weight loss efficiency in obese men: the MATADOR study. Int J Obes 2018;42(2):129–138."},
	{10, "Peos JJ et al. Continuous versus intermittent dieting for fat loss and fat-free mass retention in resistance-trained adults: the ICECAP trial. Med Sci Sports Exerc 2021;53(8):1685–1698."},
	{11, "Trexler ET, Smith-Ryan AE, Norton LE. Metabolic adaptation to weight loss: implications for the athlete. J Int Soc Sports Nutr 2014;11:7."},
	{12, "Peos JJ et al. Intermittent dieting: theoretical considerations for the athlete. Sports 2019;7(1):22."},
	{13, "Hall KD, Kahan S. Maintenance of lost weight and long-term management of obesity. Med Clin North Am 2018;102(1):183–197."},
	{14, "Fothergill E et al. Persistent metabolic adaptation 6 years after \"The Biggest Loser\" competition. Obesity 2016;24(8):1612–1619."},
	{15, "Iraki J et al. Nutrition recommendations for bodybuilders in the off-season: a narrative review. Sports 2019;7(7):154."},
	{16, "Kyle UG et al. Bioelectrical impedance analysis—part I: review of principles and methods. Clin Nutr 2004;23(5):1226–1243."},
	{17, "Ward LC. Bioelectrical impedance analysis for body composition assessment: reflections on accuracy, clinical utility, and standardisation. Eur J Clin Nutr 2019;73(2):194–199."},
	{18, "Campbell BI et al. Intermittent energy restriction attenuates the loss of fat-free mass in resistance trained individuals: a randomized controlled trial. J Funct Morphol Kinesiol 2020;5(1):19."},
	{19, "Halson SL. Monitoring training load to understand fatigue in athletes. Sports Med 2014;44(Suppl 2):S139–S147."},
	{20, "Saw AE, Main LC, Gastin PB. Monitoring the athlete training response: subjective self-reported measures trump commonly used objective measures. Br J Sports Med 2016;50(5):281–291."},
	{21, "Bell L et al. Integrating deloading into strength and physique sports training programmes: an international Delphi consensus approach. Sports Med Open 2023;9:87."},
	{22, "Schoenfeld BJ, Ogborn D, Krieger JW. Effects of resistance training frequency on measures of muscle hypertrophy: a systematic review and meta-analysis. Sports Med 2016;46(11):1689–1697."},
	{23, "Schoenfeld BJ, Ogborn D, Krieger JW. Dose-response relationship between weekly resistance training volume and increases in muscle mass. J Sports Sci 2017;35(11):1073–1082."},
	{24, "Bickel CS, Cross JM, Bamman MM. Exercise dosing to retain resistance training adaptations in young and older adults. Med Sci Sports Exerc 2011;43(7):1177–1187."},
	{25, "Helms ER et al. Recommendations for natural bodybuilding contest preparation: resistance and cardiovascular training. J Sports Med Phys Fitness 2015;55(3):164–178."},
	{26, "Burke LE, Wang J, Sevick MA. Self-monitoring in weight loss: a systematic review of the literature. J Am Diet Assoc 2011;111(1):92–102."},
	{27, "Ross R et al. Waist circumference as a vital sign in clinical practice: a Consensus Statement. Nat Rev Endocrinol 2020;16(3):177–189."},
	{28, "Barakat C et al. Body recomposition: can trained individuals build muscle and lose fat at the same time? Strength Cond J 2020;42(5):7–21."},
	{29, "Hector AJ, Phillips SM. Protein recommendations for weight loss in elite athletes: a focus on body composition and performance. Int J Sport Nutr Exerc Metab 2018;28(2):170–177."},
	{30, "Hall KD, Guo J. Obesity energetics: body weight regulation and the effects of diet composition. Gastroenterology 2017;152(7):1718–1727."},
	{31, "Thomas DT, Erdman KA, Burke LM. ACSM Joint Position Statement: Nutrition and Athletic Performance. Med Sci Sports Exerc 2016;48(3):543–568."},
	{32, "Nedeltcheva AV et al. Insufficient sleep undermines dietary efforts to reduce adiposity. Ann Intern Med 2010;153(7):435–441."},
	{33, "Jäger R, Kerksick CM, Campbell BI, et al. International Society of Sports Nutrition Position Stand: protein and exercise. J Int Soc Sports Nutr 2017;14:20."},
	{34, "Aragon AA, Schoenfeld BJ, Wildman R, et al. International society of sports nutrition position stand: diets and body composition. J Int Soc Sports Nutr 2017;14:16."},
	{35, "Institute of Medicine. Dietary Reference Intakes for Energy, Carbohydrate, Fiber, Fat, Fatty Acids, Cholesterol, Protein, and Amino Acids. Washington, DC: National Academies Press; 2005."},
	{36, "Mountjoy M, Ackerman KE, Bailey DM, et al. 2023 International Olympic Committee's (IOC) consensus statement on Relative Energy Deficiency in Sport (REDs). Br J Sports Med 2023;57(17):1073–1097."},
	{37, "Whittaker J, Wu K. Low-fat diets and testosterone in men: systematic review and meta-analysis of intervention studies. J Steroid Biochem Mol Biol 2021;210:105878."},
	{38, "Plotkin D, Coleman M, Van Every D, et al. Progressive overload without progressing load? The effects of load or repetition progression on muscular adaptations. PeerJ 2022;10:e14142."},
	{39, "Henselmans M, Bjørnsen T, Hedderman R, Vårvik FT. The effect of carbohydrate intake on strength and resistance training performance: a systematic review. Nutrients 2022;14(4):856."},
	{40, "Simão R, de Salles BF, Figueiredo T, Dias I, Willardson JM. Exercise order in resistance training. Sports Med 2012;42(3):251–265."},
	{41, "Strength Level. Strength standards by bodyweight (crowd-sourced from users' logged lifts). https://strengthlevel.com/strength-standards, accessed 2026-12-04."},
	{42, "Reynolds JM, Gordon TJ, Robergs RA. Prediction of one repetition maximum strength from multiple repetition maximum testing and anthropometry. J Strength Cond Res 2006;20(3):584–592."},
}

var superDigits = []rune("⁰¹²³⁴⁵⁶⁷⁸⁹")

// Superscript renders reference numbers as e.g. "¹˒⁴".
func Superscript(refs []int) string {
	parts := make([]string, 0, len(refs))
	for _, n := range refs {
		var b strings.Builder
		for _, c := range strconv.Itoa(n) {
			if c >= '0' && c <= '9' {
				b.WriteRune(superDigits[c-'0'])
			}
		}
		parts = append(parts, b.String())
	}
	return strings.Join(parts, "˒")
}
