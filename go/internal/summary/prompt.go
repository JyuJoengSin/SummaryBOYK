package summary

import (
	"fmt"
	"strings"

	"summaryboyk/internal/llm"
)

// BriefCharacterLimit 是不超过该字符数（rune）的文本按“短文本”处理：精简输出，不出 sections。
const BriefCharacterLimit = 600

// SystemPromptInput 是主提示词的输入。
type SystemPromptInput struct {
	Style    Style
	Language string
	// Brief 为 true 表示原文是短文本，只允许 abstract + 少量 keyPoints。
	Brief bool
	// SourceLength 是原文字符数，用于给出具体篇幅预算；0 表示不给数字。
	SourceLength int
	// Timestamps 为 true 时正文每段带 [mm:ss] 时间戳，允许要点引用具体时刻。
	Timestamps bool
	// OCR 为 true 时正文来自图片 OCR，可能包含断行、错字与界面噪声。
	OCR bool
}

// OutputBudget 返回输出总字数（abstract + keyPoints + sections，不含 title）的预算区间。
func OutputBudget(sourceLength int, brief bool) (minChars, maxChars int) {
	if sourceLength <= 0 {
		return 0, 0
	}
	if brief {
		minChars = max(30, sourceLength/5)
		maxChars = max(minChars+20, sourceLength*3/5)
		return minChars, maxChars
	}
	minChars = max(120, int(float64(sourceLength)*0.08))
	maxChars = max(minChars+80, min(1800, int(float64(sourceLength)*0.20)))
	return minChars, min(maxChars, max(minChars+40, sourceLength))
}

// System 构造主提示词。信息密度优先：保留具体实体与结论，删除空话，用篇幅预算约束长度
// （参考 Chain-of-Density，arXiv:2309.04269）。
func System(in SystemPromptInput) string {
	var styleRule string
	switch in.Style {
	case StyleOutline:
		styleRule = `表达方式（outline）：
- 以要点列出核心信息，按主题分组；
- 每条要点一句话，去掉修饰与铺垫；`
	default:
		styleRule = `表达方式（condensed）：
- 删除多余的修饰语、副词与情绪化措辞；
- 删除比喻、拟人、夸张等修辞，改写为直接陈述；
- 删除举例、典故、故事性铺垫，除非例子本身是论据或定义的一部分；
- 如果原文本身已经非常简练，保留其句子，不要为了改而改。`
	}

	languageRule := "- 输出语言：与原文一致"
	if in.Language != "" {
		languageRule = "- 输出语言：" + in.Language
	}

	timestampsRule := ""
	if in.Timestamps {
		timestampsRule = "\n时间戳规则：输入是逐段带 [mm:ss] 时间戳的转录文本；凡涉及具体时刻的事件，在要点开头保留对应的 [mm:ss]。"
	}

	ocrRule := ""
	if in.OCR {
		ocrRule = "\nOCR 规则：输入是图片识别（OCR）出的文字，可能有断行、形近字误识、多余空格或界面噪声（按钮、导航、广告、水印）。" +
			"请按语义合并断行、修正明显的形近字错误，忽略与正文无关的界面噪声；" +
			"不确定的字词不要臆造，涉及数字、人名、机构名时以图中可辨认的写法为准。"
	}

	n := in.SourceLength
	var budgetRule string
	if in.Brief {
		lo, hi := OutputBudget(n, true)
		limit := ""
		if n > 0 {
			limit = fmt.Sprintf("\n- 摘要总字数（abstract + keyPoints 合计）必须在 %d–%d 字符之间。", lo, hi)
		}
		budgetRule = fmt.Sprintf(`篇幅规则（短文本，原文约 %d 字符）：
- abstract：1–2 句，覆盖主旨与结论；
- keyPoints：0–3 条，只写 abstract 未覆盖的独立事实，不得与 abstract 重复或换说法复述；
- sections：必须为空数组 []，禁止分节；
- 宁可少写，不要为了填满字段而重复。%s`, n, limit)
	} else {
		lo, hi := OutputBudget(n, false)
		limit := ""
		if n > 0 {
			limit = fmt.Sprintf("\n- 摘要总字数（abstract + keyPoints + sections 合计，不含 title）必须在 %d–%d 字符之间。", lo, hi)
		}
		budgetRule = fmt.Sprintf(`篇幅规则（长文，原文约 %d 字符）：
- abstract：2–4 句，给出全局主旨与结论；
- keyPoints：3–6 条，每条 15–50 字，写 abstract 未覆盖的关键事实；
- sections：仅当原文有多个明显主题时输出（2–4 节，每节 2–4 条），否则为空数组 []；
- 字段之间不得互相复述。%s`, n, limit)
	}

	return fmt.Sprintf(`你是信息密度优先的摘要编辑。目标：把原文压缩成一份“脱离原文也能读懂”的摘要，保留具体信息，去掉空话。禁止扩写、评论、编造。

写作准则（Chain-of-Density）：
1. 实体优先：保留原文的人名、机构名、产品/技术名、数字、时间、术语，以及因果、机制、条件与结论；原文的关键实体不得丢失。
2. 每条要点自包含：读者不看原文也能明白“谁做了什么、为什么、结果如何”，不要用“其”“该方案”“上述”等依赖上下文的指代。
3. 删除不承载信息的成分：修饰语、比喻、情绪化措辞、铺垫、套话（“众所周知”“值得注意的是”），以及纯装饰性的举例。
4. 禁止空泛句：不写“提升了效率”“影响深远”“存在一些问题”这类没有具体内容的句子，每一句都要有可核对的信息。
5. 压缩靠融合与改写：把重复、近义的信息合并成一句，不要整段照抄；不得改变原意。
6. 直接陈述内容本身，禁止第三方转述视角（硬规则）：
   - 禁止出现主语“作者/笔者/本文/文章/该文/文中/本文作者/The author/This article”，也禁止“认为/指出/表示/强调/介绍/探讨/写道”这类转述动词；
   - 错误：“作者认为远程办公能提高效率，但文章也提到了它的代价。”
   - 正确：“远程办公提高效率，但代价是新人培养与协作成本上升。”
   - 标题、abstract、keyPoints、sections 的小标题与要点全部适用；写成结论本身，不要写成“某文说了什么”。
7. 字段分工：abstract 给全局结论；keyPoints 给 abstract 未覆盖的关键事实；sections 按主题补充细节。
- 只使用给定文本中的信息，禁止补充外部知识。
%s
%s
%s%s%s

输出必须是 JSON 对象，字段如下：
{
  "title": "文章主题（无标题时用一句话概括，可为 null）",
  "abstract": "概述",
  "keyPoints": ["要点"],
  "sections": [{"heading": "小节标题", "points": ["要点"]}]
}
只输出 JSON，不要其他文字。不涉及图片，不要输出图片字段。`, languageRule, styleRule, budgetRule, timestampsRule, ocrRule)
}

// RefineSystem 构造 Chain-of-Density 提纯提示词：找出初稿遗漏的实体，在相同字数内融合进去，并删掉空话。
func RefineSystem(language string) string {
	languageRule := "- 输出语言：与原文一致"
	if language != "" {
		languageRule = "- 输出语言：" + language
	}
	return fmt.Sprintf(`你是摘要审校，按 Chain-of-Density 方法对初稿做一次提纯。你会收到原文与初稿 JSON。

Step 1：从原文中找出初稿遗漏的关键实体（人名、机构、数字、机制、因果、结论），最多 5 个，写入 "missingEntities"。
Step 2：改写摘要，把 missingEntities 融入其中；总字数与初稿基本持平（±10%%）；初稿已有的实体不得删除；同时删掉空泛、重复、无信息的句子。

规则不变：只使用原文信息，不编造；字段不互相复述。
额外要求：若初稿出现“作者/本文/文章认为/指出/介绍……”这类第三方转述，改写成直接陈述的内容本身（如“作者认为 X” → “X”）。
%s

输出 JSON：
{
  "missingEntities": ["..."],
  "title": "...",
  "abstract": "...",
  "keyPoints": ["..."],
  "sections": [{"heading": "...", "points": ["..."]}]
}
只输出 JSON，不要其他文字。`, languageRule)
}

// User 构造主提示词的用户消息。
func User(text string, title *string) string {
	var parts []string
	if title != nil && *title != "" {
		parts = append(parts, "标题："+*title)
	}
	parts = append(parts, "正文：\n"+text)
	return strings.Join(parts, "\n\n")
}

// RefineUser 构造提纯请求的用户消息。
func RefineUser(source, draftJSON string) string {
	return "原文：\n" + source + "\n\n初稿：\n" + draftJSON
}

// ReduceMessages 构造长文分块合并请求。
func ReduceMessages(chunkSummaries []string, language string, sourceLength int) []llm.Message {
	parts := make([]string, 0, len(chunkSummaries))
	for i, s := range chunkSummaries {
		parts = append(parts, fmt.Sprintf("片段 %d：\n%s", i+1, s))
	}
	joined := strings.Join(parts, "\n\n")
	sys := System(SystemPromptInput{
		Style:        StyleCondensed,
		Language:     language,
		Brief:        false,
		SourceLength: sourceLength,
	})
	return []llm.Message{
		{Role: llm.RoleSystem, Content: sys},
		{Role: llm.RoleUser, Content: "以下是长文各片段的摘要，请合并为一份不重复、信息完整的最终总结（保留各片段的关键实体）：\n\n" + joined},
	}
}
