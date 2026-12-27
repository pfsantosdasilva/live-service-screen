package control

import "context"

// SampleOrder is a made-up order with placeholder text, to try the controls
// with.
type SampleOrder struct{}

// Current returns the sample.
func (SampleOrder) Current(context.Context) (Order, error) {
	return Order{Service: "exemplo", Items: []Item{
		{ID: "exemplo-musica", Title: "Música de exemplo", Slides: []Slide{
			{Text: "Primeira linha da estrofe de exemplo\nSegunda linha da estrofe de exemplo", Label: "Estrofe 1"},
			{Text: "Primeira linha do refrão de exemplo\nSegunda linha do refrão de exemplo", Label: "Refrão"},
		}},
		{ID: "exemplo-leitura", Title: "Leitura de exemplo", Slides: []Slide{
			{Text: "Aqui aparece o texto da leitura bíblica.", Label: "Leitura de exemplo"},
		}},
		{ID: "exemplo-aviso", Title: "Aviso de exemplo", Slides: []Slide{
			{Text: "Este é um aviso de exemplo.\nDepois do culto teremos um café.", Label: "Avisos"},
		}},
	}}, nil
}
