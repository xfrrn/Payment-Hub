package reconciliation

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"payment-hub/internal/domain"
)

type Entry struct {
	Kind     domain.Kind `json:"kind"`
	Number   string      `json:"number"`
	Amount   int64       `json:"amount"`
	Fee      int64       `json:"fee"`
	SubMchID string      `json:"sub_mchid"`
	Receiver string      `json:"receiver,omitempty"`
}

func Cents(value string) (int64, error) {
	value = clean(value)
	negative := strings.HasPrefix(value, "-")
	if negative {
		value = strings.TrimPrefix(value, "-")
	}
	parts := strings.Split(value, ".")
	if len(parts) > 2 || parts[0] == "" {
		return 0, errors.New("invalid decimal amount")
	}
	for _, part := range parts {
		for _, r := range part {
			if r < '0' || r > '9' {
				return 0, errors.New("invalid decimal amount")
			}
		}
	}
	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || whole > 1_000_000_000_000 {
		return 0, errors.New("decimal amount out of range")
	}
	var fraction int64
	if len(parts) == 2 {
		if len(parts[1]) > 2 || len(parts[1]) == 0 {
			return 0, errors.New("amount has sub-cent precision")
		}
		fraction, err = strconv.ParseInt(parts[1]+strings.Repeat("0", 2-len(parts[1])), 10, 64)
		if err != nil {
			return 0, err
		}
	}
	amount := whole*100 + fraction
	if negative {
		amount = -amount
	}
	return amount, nil
}

func clean(s string) string { return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "`")) }

func table(data []byte, required string) ([]map[string]string, error) {
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if !utf8.Valid(data) {
		return nil, errors.New("账单必须为 UTF-8 CSV")
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	header, err := r.Read()
	if err != nil {
		return nil, fmt.Errorf("missing bill header: %w", err)
	}
	keys := make(map[string]bool)
	for i := range header {
		header[i] = clean(header[i])
		if keys[header[i]] {
			return nil, errors.New("duplicate bill column")
		}
		keys[header[i]] = true
	}
	if !keys[required] {
		return nil, fmt.Errorf("账单缺少 %s 列，拒绝将未知格式记为对账成功", required)
	}
	var rows []map[string]string
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(row) > 0 && strings.HasPrefix(clean(row[0]), "总") {
			break
		}
		if len(row) != len(header) {
			return nil, errors.New("bill row width mismatch")
		}
		m := make(map[string]string, len(row))
		for i, v := range row {
			m[header[i]] = clean(v)
		}
		rows = append(rows, m)
	}
	return rows, nil
}

func field(row map[string]string, names ...string) string {
	for _, n := range names {
		if v := row[n]; v != "" {
			return v
		}
	}
	return ""
}

func ParseTrade(data []byte, subMchID string) ([]Entry, error) {
	rows, err := table(data, "商户订单号")
	if err != nil {
		return nil, err
	}
	var entries []Entry
	seen := map[string]bool{}
	for _, row := range rows {
		mch := field(row, "特约商户号", "子商户号")
		if mch != subMchID {
			return nil, errors.New("交易账单商户号不一致")
		}
		currency := field(row, "货币种类", "币种")
		if currency != "CNY" {
			return nil, errors.New("交易账单币种不受支持")
		}
		kind := domain.Pay
		number := row["商户订单号"]
		amountValue := field(row, "订单金额", "总金额")
		if row["交易状态"] == "REFUND" {
			if row["退款状态"] != "SUCCESS" {
				continue
			}
			kind = domain.Refund
			number = row["商户退款单号"]
			amountValue = field(row, "申请退款金额", "退款金额")
		} else if row["交易状态"] != "SUCCESS" {
			continue
		}
		amount, err := Cents(amountValue)
		if err != nil || amount < 0 {
			return nil, errors.New("交易账单金额不合法")
		}
		fee := int64(0)
		if row["手续费"] != "" {
			fee, err = Cents(row["手续费"])
			if err != nil {
				return nil, err
			}
		}
		key := string(kind) + ":" + number
		if number == "" || number == "0" || seen[key] {
			return nil, errors.New("交易账单单号为空或重复")
		}
		seen[key] = true
		entries = append(entries, Entry{Kind: kind, Number: number, Amount: amount, Fee: fee, SubMchID: mch})
	}
	return entries, nil
}

func ParseSharing(data []byte, subMchID string) ([]Entry, error) {
	rows, err := table(data, "商户分账单号")
	if err != nil {
		return nil, err
	}
	var entries []Entry
	seen := map[string]bool{}
	for _, row := range rows {
		mch := field(row, "分账方商户号", "特约商户号", "子商户号")
		if mch != subMchID {
			return nil, errors.New("分账账单商户号不一致")
		}
		kind := domain.Split
		number := row["商户分账单号"]
		amountValue := row["分账金额"]
		if returnNo := row["商户回退单号"]; returnNo != "" && returnNo != "0" {
			kind = domain.Return
			number = returnNo
			amountValue = row["回退金额"]
		}
		amount, err := Cents(amountValue)
		if err != nil || amount < 0 {
			return nil, errors.New("分账账单金额不合法")
		}
		receiver := field(row, "分账接收方帐号", "分账接收方账号", "接收方账号")
		key := string(kind) + ":" + number + ":" + receiver
		if number == "" || seen[key] {
			return nil, errors.New("分账账单单号为空或重复")
		}
		seen[key] = true
		entries = append(entries, Entry{Kind: kind, Number: number, Amount: amount, SubMchID: mch, Receiver: receiver})
	}
	return entries, nil
}

type Local struct {
	Kind           domain.Kind
	Number         string
	Amount         int64
	Status         domain.Status
	Receiver       string
	ExpectedOnDate bool
}
type Difference struct {
	Key      string `json:"key"`
	Kind     string `json:"kind"`
	Number   string `json:"number"`
	Expected int64  `json:"expected"`
	Actual   int64  `json:"actual"`
	Detail   string `json:"detail"`
}

func Compare(local []Local, entries []Entry) []Difference {
	byNumber := map[string]Local{}
	seen := map[string]bool{}
	for _, l := range local {
		byNumber[string(l.Kind)+":"+l.Number] = l
	}
	var diffs []Difference
	for _, e := range entries {
		key := string(e.Kind) + ":" + e.Number
		seen[key] = true
		l, ok := byNumber[key]
		if !ok {
			diffs = append(diffs, Difference{key, "CHANNEL_ONLY", e.Number, 0, e.Amount, "渠道有成功资金记录，Hub 没有关联操作"})
			continue
		}
		if l.Status != domain.Succeeded {
			diffs = append(diffs, Difference{key, "LOCAL_PENDING", e.Number, l.Amount, e.Amount, "渠道成功，Hub 尚未确认成功；需核对原操作"})
		} else if l.Amount != e.Amount {
			diffs = append(diffs, Difference{key, "AMOUNT_MISMATCH", e.Number, l.Amount, e.Amount, "渠道金额与不可变操作金额不一致"})
		} else if e.Receiver != "" && l.Receiver != e.Receiver {
			diffs = append(diffs, Difference{key, "RECEIVER_MISMATCH", e.Number, l.Amount, e.Amount, "实际接收方与协议快照不一致"})
		}
	}
	for _, l := range local {
		key := string(l.Kind) + ":" + l.Number
		if l.ExpectedOnDate && l.Status == domain.Succeeded && !seen[key] {
			diffs = append(diffs, Difference{key, "LOCAL_ONLY", l.Number, l.Amount, 0, "Hub 已确认成功，但当日渠道账单没有对应记录"})
		}
	}
	return diffs
}
