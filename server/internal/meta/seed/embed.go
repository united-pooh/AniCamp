package seed

import (
	_ "embed"
	"encoding/json"
)

//go:embed seed.json
var defaultData []byte

// Default 返回随二进制内嵌的演示种子数据集。
func Default() (*Dataset, error) {
	var ds Dataset
	if err := json.Unmarshal(defaultData, &ds); err != nil {
		return nil, err
	}
	return &ds, nil
}
