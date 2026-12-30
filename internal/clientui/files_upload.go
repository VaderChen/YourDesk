package clientui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"sync"

	"yourdesk/internal/agentremote"
)

const (
	uploadBlock = 4096 // 舊版被控端單次寫入的上限；新版會告知較大的上限。
	uploadBatch = 4    // 介面單次要求最多包含的區塊數，與 files-core.js 的 BATCH 相同。
)

// writeParams 產生單一區塊的參數。data 排在最前面，後續程序才能直接取用內容而不必掃描。
func writeParams(id json.RawMessage, offset int64, block []byte) json.RawMessage {
	params := make([]byte, 0, base64.StdEncoding.EncodedLen(len(block))+len(id)+64)
	params = base64.StdEncoding.AppendEncode(append(params, `{"data":"`...), block)
	params = append(append(append(params, `","id":`...), id...), `,"offset":`...)
	return append(strconv.AppendInt(params, offset, 10), `,"wait":true}`...)
}

// writeFileBlocks 將介面一次交付的連續資料拆成被控端接受的區塊並同時送出，
// 使在途區塊數不受瀏覽器對同一來源的連線數限制。被控端依檔案順序寫入提前抵達的區塊。
// 全部區塊都有結果才返回，呼叫端接著取消或續傳時不會與舊寫入交錯；失敗時回報最前面的原因。
func writeFileBlocks(ctx context.Context, raw json.RawMessage, data []byte, write func(context.Context, json.RawMessage) (agentremote.Response, error)) (agentremote.Response, error) {
	var in struct {
		ID     string `json:"id"`
		Offset int64  `json:"offset"`
		Block  int    `json:"block"` // 每塊的大小；由介面依被控端告知的上限決定。
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil || in.Offset < 0 || in.Block < uploadBlock || in.Block > downloadMaxBlock || len(data) == 0 || len(data) > uploadBatch*in.Block {
		return agentremote.Response{}, errors.New("上傳區塊無效或過大")
	}
	id, err := json.Marshal(in.ID)
	if err != nil {
		return agentremote.Response{}, err
	}
	type result struct {
		out agentremote.Response
		err error
	}
	results := make([]result, (len(data)+in.Block-1)/in.Block)
	var workers sync.WaitGroup
	for i := range results {
		start := i * in.Block
		block := data[start:min(start+in.Block, len(data))]
		offset := in.Offset + int64(start)
		workers.Go(func() {
			out, err := write(ctx, writeParams(id, offset, block))
			var confirmed struct {
				NextOffset int64 `json:"nextOffset"`
			}
			if err == nil && (json.Unmarshal(out.Result, &confirmed) != nil || confirmed.NextOffset != offset+int64(len(block))) {
				err = errors.New("被控端回覆的寫入位置不符")
			}
			results[i] = result{out, err}
		})
	}
	workers.Wait()
	for _, r := range results {
		if r.err != nil {
			return r.out, r.err
		}
	}
	return results[len(results)-1].out, nil
}
