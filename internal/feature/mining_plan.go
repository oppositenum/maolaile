package feature

import "fmt"

const (
	forkID   = 184
	rocketID = 185
	bombID   = 186
)

type mineBoard [8][7]int

type mineReward struct {
	Score   int `json:"score"`
	Forks   int `json:"184"`
	Rockets int `json:"185"`
	Bombs   int `json:"186"`
}

func (r *mineReward) add(other mineReward) {
	r.Score += other.Score
	r.Forks += other.Forks
	r.Rockets += other.Rockets
	r.Bombs += other.Bombs
}

func (r mineReward) items() int {
	return r.Forks + r.Rockets + r.Bombs
}

type minePlan struct {
	item, row, column int
	hits              int
	reward            mineReward
}

func (p *minePlan) include(cell int) {
	switch cell {
	case 1:
		if p.item != bombID {
			p.hits++
		}
	case 3:
		p.reward.Score += 5
	case 4:
		p.reward.Score += 10
	case 5:
		p.reward.Score += 20
	case 6:
		p.reward.Forks++
	case 7:
		p.reward.Rockets++
	case 8:
		p.reward.Bombs++
	}
}

func readBoard(data map[string]any) (mineBoard, error) {
	var board mineBoard
	mine, _ := data["mine"].(map[string]any)
	rows, _ := mine["grids"].([]any)
	if len(rows) != len(board) {
		return board, fmt.Errorf("矿洞数据缺失或行数不符")
	}
	for y, row := range rows {
		cells, _ := row.([]any)
		if len(cells) != len(board[y]) {
			return board, fmt.Errorf("矿洞第 %d 行列数不符", y)
		}
		for x, v := range cells {
			n, ok := v.(float64)
			if !ok || n < -1 || n > 8 || float64(int(n)) != n {
				return board, fmt.Errorf("矿洞第 %d 行第 %d 列状态无效", y, x)
			}
			board[y][x] = int(n)
		}
	}
	return board, nil
}

// Compare in column order. The original map iteration made equal choices unstable.
func (p minePlan) prefer(next minePlan) minePlan {
	if p.item == 0 {
		return next
	}
	a, b := p.reward, next.reward
	moreTools := b.Forks > a.Forks || b.Rockets > a.Rockets || b.Bombs > a.Bombs
	if b.Score > a.Score {
		if p.item == forkID && b.Score == 5 && a.items() > 0 {
			return p
		}
		return next
	}
	if b.Score < a.Score && !(p.item == forkID && a.Score == 5) {
		return p
	}
	if moreTools || (p.item == forkID && a.Score == 0 && b.Score == 0 && next.row > p.row) {
		return next
	}
	return p
}

func (board mineBoard) choose() minePlan {
	var fork, rocket, bomb minePlan
	for x, cell := range board[6] {
		f := minePlan{item: forkID, column: x, row: 6, hits: 1}
		if cell != -1 {
			if board[5][x] == -1 {
				f.include(cell)
				fork = fork.prefer(f)
			}
			continue
		}
		if board[7][x] != -1 {
			f.row = 7
			f.include(board[7][x])
			fork = fork.prefer(f)
		}
		r := minePlan{item: rocketID, column: x, row: 6, hits: 1}
		for _, value := range board[6] {
			r.include(value)
		}
		rocket = rocket.prefer(r)
		b := minePlan{item: bombID, column: x, row: 6, hits: 1}
		for y := 5; y <= 7; y++ {
			for col := max(0, x-1); col <= min(6, x+1); col++ {
				b.include(board[y][col])
			}
		}
		bomb = bomb.prefer(b)
	}
	if rocket.item == 0 {
		return minePlan{}
	}
	f, r, b := fork.reward, rocket.reward, bomb.reward
	// Same thresholds and tie handling as the original doneRewards.
	switch {
	case f.Score == r.Score && r.Score == b.Score:
		if f.items() == r.items() && r.items() == b.items() {
			return fork
		}
		if b.items() >= max(f.items(), r.items()) {
			return bomb
		}
		if r.items() >= f.items() {
			return rocket
		}
	case f.Score > r.Score:
		if b.Score >= f.Score && b.Score > 20 {
			return bomb
		}
	case b.Score > r.Score && b.Score > 20:
		return bomb
	case r.Score >= 15 || (r.Score > b.Score && r.Rockets > 0 && rocket.hits == 1):
		return rocket
	}
	return fork
}
