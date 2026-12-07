// taskcatalog.go 面板任务目录：把「能做哪些任务、每个任务怎么处理」收敛到后端一处。
//
// 之前前端 app.js 里还硬编码了一份 AUTO_TASKS，加任务时要改两处，必然漂移。
// 现在统一由 GET /panel/api/tasks/actions 下发，前端只按 capability 渲染：
//   auto    → 显示「一键完成」按钮
//   desktop → 显示「需桌面端」标签
//   manual  → 显示「人工任务」标签
// 上游下发、目录里却没有的任务码，前端会显示「官方新任务（未支持）」。
package panel

// TaskActionView 任务目录条目（HTTP 响应与前端共用）。
type TaskActionView struct {
	Code       string `json:"code"`
	Name       string `json:"name"`
	Desc       string `json:"desc"`
	Capability string `json:"capability"` // auto | desktop | manual
	Attempt    bool   `json:"attempt"`    // 尝试型：上游未完全证实可脚本化
}

// taskCatalogExtra 只登记、不自动执行的任务。它们同样会出现在上游任务列表里，
// 登记下来前端才能明确告诉用户「这是人工/桌面任务」，而不是看起来像漏做。
var taskCatalogExtra = []autoAction{
	{
		TaskCode: "wb_finder_follow", Name: "关注公众号/视频号", Capability: CapManual,
		Desc: "需在微信内关注公众号与视频号，脚本不可代做",
	},
	{
		TaskCode: "wb_wechat_oa_subscribe_task", Name: "关注公众号", Capability: CapManual,
		Desc: "需在微信内关注公众号，脚本不可代做",
	},
	{
		TaskCode: "Expert_Philanthropy", Name: "公益专家", Capability: CapManual,
		Desc: "需真实捐款，不做自动化",
	},
	{
		TaskCode: "workstation_expert", Name: "工作台搭建师", Capability: CapDesktop,
		Desc: "需官方桌面端的专家资源链接交互，纯 API 不计数",
	},
}

// TaskCatalog 返回完整任务目录：自动动作在前（执行顺序），只登记条目在后。
func TaskCatalog() []TaskActionView {
	out := make([]TaskActionView, 0, len(autoActions)+len(taskCatalogExtra))
	for _, a := range autoActions {
		out = append(out, TaskActionView{
			Code: a.TaskCode, Name: a.Name, Desc: a.Desc,
			Capability: CapAuto, Attempt: a.Attempt,
		})
	}
	for _, a := range taskCatalogExtra {
		out = append(out, TaskActionView{
			Code: a.TaskCode, Name: a.Name, Desc: a.Desc,
			Capability: a.Capability,
		})
	}
	return out
}

// taskCatalogMap 任务码 → 目录条目，供任务列表标注使用。
func taskCatalogMap() map[string]TaskActionView {
	m := make(map[string]TaskActionView, len(autoActions)+len(taskCatalogExtra))
	for _, v := range TaskCatalog() {
		m[v.Code] = v
	}
	return m
}
