package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	_ "golang.org/x/image/webp"
)

// Imagen de archivo: 1 de octubre de 2014.
// Esta fecha selecciona la publicación; NO es la fecha del archivo descargado.
const direccionNASA = "https://science.nasa.gov/wp-json/wp/v2/apod-basic/141001"

// Las etiquetas json relacionan los campos de Go con los del servidor.
type Publicacion struct {
	Titulo string `json:"title"`
	Tipo   string `json:"media_type"`
	Imagen string `json:"hdurl"`
}

// Ebitengine utiliza estos tres métodos para mantener la ventana abierta.
type Visor struct {
	imagen *ebiten.Image
	ancho  int
	alto   int
}

func (v *Visor) Update() error { return nil }

func (v *Visor) Draw(pantalla *ebiten.Image) {
	opciones := &ebiten.DrawImageOptions{}
	original := v.imagen.Bounds()
	opciones.GeoM.Scale(float64(v.ancho)/float64(original.Dx()),
		float64(v.alto)/float64(original.Dy()))
	opciones.Filter = ebiten.FilterLinear
	pantalla.DrawImage(v.imagen, opciones)
}

func (v *Visor) Layout(anchoExterior, altoExterior int) (int, int) {
	return v.ancho, v.alto
}

// Descarga con tiempo límite y comprobación del estado HTTP.
func descargar(direccion string, limite int64) ([]byte, error) {
	cliente := &http.Client{Timeout: 90 * time.Second}
	respuesta, err := cliente.Get(direccion)
	if err != nil {
		return nil, fmt.Errorf("no se pudo conectar: %w", err)
	}
	defer respuesta.Body.Close()
	if respuesta.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("el servidor respondió: %s", respuesta.Status)
	}
	datos, err := io.ReadAll(io.LimitReader(respuesta.Body, limite+1))
	if err != nil {
		return nil, err
	}
	if int64(len(datos)) > limite {
		return nil, fmt.Errorf("el archivo supera el límite de descarga")
	}
	return datos, nil
}

// Evita sobrescribir una imagen si se ejecuta varias veces el mismo día.
func guardar(datos []byte, extension string) (string, error) {
	if err := os.MkdirAll("imagenes", 0755); err != nil {
		return "", err
	}
	// En Go, 2006-01-02 es la plantilla para año-mes-día.
	base := "Imagen_" + time.Now().Format("2006-01-02")
	for numero := 1; ; numero++ {
		nombre := base
		if numero > 1 {
			nombre += fmt.Sprintf("_%d", numero)
		}
		ruta := filepath.Join("imagenes", nombre+extension)
		archivo, err := os.OpenFile(ruta, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, errEscritura := archivo.Write(datos)
		errCierre := archivo.Close()
		if errEscritura != nil || errCierre != nil {
			os.Remove(ruta)
			return "", fmt.Errorf("no se pudo guardar la imagen: %v / %v", errEscritura, errCierre)
		}
		return ruta, nil
	}
}

func ejecutar() error {
	fmt.Println("Consultando la publicación de la NASA...")
	datosJSON, err := descargar(direccionNASA, 5*1024*1024)
	if err != nil {
		return err
	}
	var publicacion Publicacion
	if err := json.Unmarshal(datosJSON, &publicacion); err != nil {
		return fmt.Errorf("JSON no válido: %w", err)
	}
	if publicacion.Tipo != "image" || publicacion.Imagen == "" {
		return fmt.Errorf("esta publicación no contiene una imagen descargable")
	}
	if publicacion.Titulo == "" {
		return fmt.Errorf("la publicación no contiene título")
	}

	// CRITERIO 3: conservar la extensión original de la URL, sin sus parámetros.
	u, err := url.Parse(publicacion.Imagen)
	if err != nil {
		return err
	}
	extension := path.Ext(u.Path)
	esperados := map[string]string{
		".jpg": "jpeg", ".jpeg": "jpeg", ".png": "png",
		".gif": "gif", ".webp": "webp",
	}
	formatoEsperado, admitido := esperados[strings.ToLower(extension)]
	if !admitido {
		return fmt.Errorf("extensión no admitida por este visor: %q", extension)
	}

	fmt.Println("Descargando:", publicacion.Titulo)
	datosImagen, err := descargar(publicacion.Imagen, 50*1024*1024)
	if err != nil {
		return err
	}
	configuracion, formato, err := image.DecodeConfig(bytes.NewReader(datosImagen))
	if err != nil {
		return fmt.Errorf("el contenido descargado no es una imagen compatible: %w", err)
	}
	if formato != formatoEsperado {
		return fmt.Errorf("el formato recibido (%s) no coincide con la extensión %s", formato, extension)
	}
	if configuracion.Width <= 0 || configuracion.Height <= 0 ||
		int64(configuracion.Width)*int64(configuracion.Height) > 40000000 {
		return fmt.Errorf("dimensiones de imagen no admitidas")
	}
	imagen, _, err := image.Decode(bytes.NewReader(datosImagen))
	if err != nil {
		return err
	}

	// CRITERIO 2: nombre con la fecha real de descarga.
	// Se guardan los bytes originales: no se convierte ni recomprime la imagen.
	ruta, err := guardar(datosImagen, extension)
	if err != nil {
		return err
	}

	// CRITERIO 4: partir de las dimensiones de la imagen.
	// Si excede el 80 % de la pantalla, reducir la vista proporcionalmente.
	ancho, alto := configuracion.Width, configuracion.Height
	anchoMaximo, altoMaximo := 1000, 700
	if monitor := ebiten.Monitor(); monitor != nil {
		w, h := monitor.Size()
		if w > 0 && h > 0 {
			anchoMaximo, altoMaximo = w*8/10, h*8/10
		}
	}
	escala := math.Min(1, math.Min(float64(anchoMaximo)/float64(ancho),
		float64(altoMaximo)/float64(alto)))
	anchoVentana := max(1, int(math.Round(float64(ancho)*escala)))
	altoVentana := max(1, int(math.Round(float64(alto)*escala)))
	ebiten.SetWindowSize(anchoVentana, altoVentana)

	// CRITERIO 1: título recibido en el JSON.
	ebiten.SetWindowTitle(publicacion.Titulo)

	fmt.Println("Archivo guardado:", ruta)
	fmt.Printf("Imagen original: %d x %d píxeles\n", ancho, alto)
	fmt.Printf("Ventana: %d x %d\n", anchoVentana, altoVentana)
	fmt.Println("Cierra la ventana de la imagen para terminar.")
	visor := &Visor{ebiten.NewImageFromImage(imagen), anchoVentana, altoVentana}
	return ebiten.RunGame(visor)
}

func main() {
	log.SetFlags(0)
	if err := ejecutar(); err != nil {
		log.Fatal("Error: ", err)
	}
}
