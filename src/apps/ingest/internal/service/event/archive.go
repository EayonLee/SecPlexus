package event

import "strings"

// ValidArchive 校验已有归一化事件的派生值和字段，不重写任何已签发的数据。
func (c *Catalog) ValidArchive(d map[string]any) bool {
	if _, ok := d["raw_data"]; ok {
		return false
	}
	uid, u := Integer(d["class_uid"])
	activity, a := Integer(d["activity_id"])
	category, k := Integer(d["category_uid"])
	kind, t := Integer(d["type_uid"])
	class := c.classes[uid]
	if !u || !a || !k || !t || class == nil || class.Category != category || kind != 100*uid+activity {
		return false
	}
	metadata, _ := d["metadata"].(map[string]any)
	spx, _ := metadata["spx"].(map[string]any)
	product, _ := metadata["product"].(map[string]any)
	vendor, _ := product["vendor_name"].(string)
	name, _ := product["name"].(string)
	if metadata["version"] != c.OCSFVersion || spx["contract_version"] != c.ContractVersion || strings.TrimSpace(vendor) == "" || strings.TrimSpace(name) == "" {
		return false
	}
	method, _ := ValueAt(d, "http_request.http_method")
	m, _ := method.(string)
	if want, ok := class.HTTPActivities[m]; ok && want != activity {
		return false
	}
	return validateFields(d, class) == nil
}
