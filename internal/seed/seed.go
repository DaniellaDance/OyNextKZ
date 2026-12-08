// Package seed populates a fresh store with a demo tenant, API keys, trilingual
// content, an editorial rule and a running A/B experiment, so the platform can
// be explored immediately after `go run ./cmd/oynext`.
package seed

import (
	"time"

	"github.com/DaniellaDance/OyNextKZ/internal/content"
	"github.com/DaniellaDance/OyNextKZ/internal/model"
	"github.com/DaniellaDance/OyNextKZ/internal/store"
)

// Demo tenant and token identities.
const (
	TenantID   = "demo-media"
	TenantName = "Demo Media (пилотное издание)"
)

// Token keys are fixed for the demo so the dashboard and load generator work
// without extra configuration. Rotate them before any real deployment.
const (
	IngestToken  = "demo-ingest-key"
	ReaderToken  = "demo-reader-key"
	EditorToken  = "demo-editor-key"
	AnalystToken = "demo-analyst-key"
	AdminToken   = "demo-admin-key"
)

type demoContent struct {
	title string
	body  string
	lang  string
	typ   string
	age   time.Duration
}

var demoItems = []demoContent{
	{
		title: "Қазақстанда жаңа технологиялық парк ашылды",
		body:  "Алматыда цифрлық стартаптарға арналған технологиялық парк ашылды. Онда жасанды интеллект және робот техникасы бойынша жобалар дамиды. Бұл бастама интернет және цифрлық экономиканы қолдайды.",
		lang:  "kk", typ: model.ContentArticle, age: 3 * time.Hour,
	},
	{
		title: "Ұлттық құрама футболдан жеңіске жетті",
		body:  "Ұлттық құрама матчта 2:1 есебімен жеңіске жетті. Жаттықтырушы команданың ойынын жоғары бағалады, келесі турнир алда.",
		lang:  "kk", typ: model.ContentArticle, age: 26 * time.Hour,
	},
	{
		title: "Мәдениет фестивалі Астанада өтті",
		body:  "Астанада халықаралық мәдениет фестивалі өтті. Театр, музыка және көрме бағдарламалары ұсынылды, кітап жәрмеңкесі де болды.",
		lang:  "kk", typ: model.ContentVideo, age: 50 * time.Hour,
	},
	{
		title: "Экономика Казахстана: инфляция замедлилась",
		body:  "Национальный банк сообщил о замедлении инфляции. Рынок отреагировал ростом, бюджет на следующий год сохраняет социальные расходы, экспорт нефти стабилен.",
		lang:  "ru", typ: model.ContentArticle, age: 2 * time.Hour,
	},
	{
		title: "Сборная Казахстана выиграла чемпионат по боксу",
		body:  "На чемпионате по боксу команда завоевала три золотые медали. Тренер отметил подготовку спортсменов, следующий турнир пройдёт осенью.",
		lang:  "ru", typ: model.ContentArticle, age: 18 * time.Hour,
	},
	{
		title: "Парламент обсудил цифровые реформы",
		body:  "Депутаты парламента обсудили законопроект о цифровых услугах. Министр рассказал о планах правительства и защите данных жителей.",
		lang:  "ru", typ: model.ContentArticle, age: 40 * time.Hour,
	},
	{
		title: "Врачи рассказали о вакцинации в регионах",
		body:  "Медицинские учреждения расширяют вакцинацию. Врачи отмечают рост числа пациентов, прошедших профилактику, и открытие новых клиник.",
		lang:  "ru", typ: model.ContentAudio, age: 72 * time.Hour,
	},
	{
		title: "Школы переходят на обновлённую программу",
		body:  "В школах вводится обновлённая программа по математике и информатике. Учителя проходят курсы, студенты получают новые гранты.",
		lang:  "ru", typ: model.ContentArticle, age: 96 * time.Hour,
	},
	{
		title: "Kazakhstan opens new tech park for AI startups",
		body:  "A new technology park in Almaty will host artificial intelligence and robotics startups. The digital hub supports internet infrastructure and data research, the government said.",
		lang:  "en", typ: model.ContentArticle, age: 5 * time.Hour,
	},
	{
		title: "National team wins boxing championship",
		body:  "The national boxing team won three gold medals at the championship. The coach praised the team preparation ahead of the next tournament.",
		lang:  "en", typ: model.ContentVideo, age: 30 * time.Hour,
	},
	{
		title: "Climate report: green projects expand in the steppe",
		body:  "An environmental report shows new climate and nature projects. Air pollution monitoring expands, and green energy investment grows across the region.",
		lang:  "en", typ: model.ContentArticle, age: 64 * time.Hour,
	},
	{
		title: "Kazakh language corpus project launched",
		body:  "A new corpus project will collect Kazakh language texts for research. Universities and teachers join the education initiative, funding comes from a state grant.",
		lang:  "en", typ: model.ContentArticle, age: 120 * time.Hour,
	},
	{
		// Intentionally short and ambiguous: lands in the editorial review queue.
		title: "Жаңалықтар",
		body:  "Қысқа хабарлама.",
		lang:  "", typ: model.ContentArticle, age: 1 * time.Hour,
	},
}

// Ensure seeds the store only when it has no tenants yet. It is idempotent.
func Ensure(st store.Backend) (bool, error) {
	var empty bool
	if err := st.Read(func(state *model.State) error {
		empty = len(state.Tenants) == 0
		return nil
	}); err != nil {
		return false, err
	}
	if !empty {
		return false, nil
	}
	now := time.Now().UTC()
	err := st.Update(func(state *model.State) error {
		state.Tenants[TenantID] = model.Tenant{
			ID:            TenantID,
			Name:          TenantName,
			Languages:     []string{"kk", "ru", "en"},
			RetentionDays: 180,
			CreatedAt:     now,
		}
		tokens := []model.Token{
			{Key: IngestToken, TenantID: TenantID, Role: model.RoleIngest, Description: "collector"},
			{Key: ReaderToken, TenantID: TenantID, Role: model.RoleReader, Description: "web widget"},
			{Key: EditorToken, TenantID: TenantID, Role: model.RoleEditor, Description: "newsroom"},
			{Key: AnalystToken, TenantID: TenantID, Role: model.RoleAnalyst, Description: "analytics"},
			{Key: AdminToken, TenantID: TenantID, Role: model.RoleAdmin, Description: "tenant admin"},
		}
		for _, t := range tokens {
			state.Tokens[t.Key] = t
		}

		for i, item := range demoItems {
			analysis := content.Analyze(item.title, item.body, item.lang)
			lang := analysis.Lang
			if !model.ValidLang(lang) {
				lang = "ru"
			}
			status := model.StatusActive
			if analysis.NeedsReview {
				status = model.StatusPending
			}
			id := "cnt_demo_" + itoa(i+1)
			state.Contents[id] = model.Content{
				ID:          id,
				TenantID:    TenantID,
				Type:        item.typ,
				Title:       item.title,
				Body:        item.body,
				URL:         "/content/" + id,
				Lang:        lang,
				Topics:      analysis.Topics,
				Tags:        analysis.Tags,
				Summary:     analysis.Summary,
				Confidence:  analysis.Confidence,
				Status:      status,
				PublishedAt: now.Add(-item.age),
				CreatedAt:   now.Add(-item.age),
			}
		}

		// Editorial rule: the language-corpus piece is promoted for a week.
		promoteTo := now.AddDate(0, 0, 7)
		state.Rules["rule_demo_promote"] = model.Rule{
			ID:        "rule_demo_promote",
			TenantID:  TenantID,
			Kind:      model.RulePromote,
			ContentID: "cnt_demo_12",
			Weight:    0.5,
			Priority:  10,
			Active:    true,
			ActiveTo:  &promoteTo,
			CreatedAt: now,
		}

		// A/B on the main block: control (popular + fresh) vs personalised.
		state.Experiments["exp_home_top"] = model.Experiment{
			ID:        "exp_home_top",
			TenantID:  TenantID,
			Block:     "home_top",
			Variants:  []string{"control", "personalized"},
			Split:     map[string]float64{"control": 0.5, "personalized": 0.5},
			Status:    model.ExperimentRunning,
			Metric:    "ctr",
			CreatedAt: now,
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [8]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
