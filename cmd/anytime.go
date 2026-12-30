package cmd

import "github.com/kern/dongxi/dongxi"

// anytimePreview follows the collapsed Anytime view. Areas and projects show
// the first three to-dos in each section, while unfiled to-dos are shown in full.
func (s *thingsState) anytimePreview(items []replayedItem, expanded bool) []replayedItem {
	const previewSize = 3
	areaTasks := make(map[string][]replayedItem)
	areaProjects := make(map[string][]replayedItem)
	projectTasks := make(map[string][]replayedItem)
	activeProjects := make(map[string]bool)
	for _, item := range items {
		if dongxi.TaskType(toInt(item.fields[dongxi.FieldType])) == dongxi.TaskTypeProject {
			activeProjects[item.uuid] = true
		}
	}
	for _, item := range items {
		area := firstString(item.fields[dongxi.FieldAreaIDs])
		if activeProjects[item.uuid] {
			areaProjects[area] = append(areaProjects[area], item)
			continue
		}
		if project := s.parentProjectID(&item); project != "" {
			if activeProjects[project] {
				projectTasks[project] = append(projectTasks[project], item)
			}
			continue
		}
		areaTasks[area] = append(areaTasks[area], item)
	}

	var areas []replayedItem
	for _, area := range s.items {
		if area.entity == string(dongxi.EntityArea) && !toBool(area.fields[dongxi.FieldTrashed]) {
			areas = append(areas, area)
		}
	}
	sortByIndex(areas)
	areaIDs := []string{""}
	for _, area := range areas {
		areaIDs = append(areaIDs, area.uuid)
	}

	var result []replayedItem
	for _, area := range areaIDs {
		tasks := areaTasks[area]
		sortByIndex(tasks)
		if !expanded && area != "" && len(tasks) > previewSize {
			tasks = tasks[:previewSize]
		}
		result = append(result, tasks...)
		projects := areaProjects[area]
		sortByIndex(projects)
		for _, project := range projects {
			tasks := projectTasks[project.uuid]
			if len(tasks) == 0 {
				continue
			}
			result = append(result, project)
			sortByIndex(tasks)
			if !expanded && len(tasks) > previewSize {
				tasks = tasks[:previewSize]
			}
			result = append(result, tasks...)
		}
	}
	return result
}
