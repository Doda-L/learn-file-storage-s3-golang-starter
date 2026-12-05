package main

import (
	"fmt"
	"net/http"

	"crypto/rand"
	"encoding/base64"
	"github.com/bootdotdev/learn-file-storage-s3-golang-starter/internal/auth"
	"github.com/google/uuid"
	"io"
	"mime"
	"os"
	"path/filepath"
)

func (cfg *apiConfig) handlerUploadThumbnail(w http.ResponseWriter, r *http.Request) {
	videoIDString := r.PathValue("videoID")
	videoID, err := uuid.Parse(videoIDString)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, "Invalid ID", err)
		return
	}

	token, err := auth.GetBearerToken(r.Header)
	if err != nil {
		respondWithError(w, http.StatusUnauthorized, "Couldn't find JWT", err)
		return
	}

	userID, err := auth.ValidateJWT(token, cfg.jwtSecret)
	if err != nil {
		respondWithError(w, http.StatusUnauthorized, "Couldn't validate JWT", err)
		return
	}

	fmt.Println("uploading thumbnail for video", videoID, "by user", userID)

	// TODO: implement the upload here
	//controllo se il video esiste, lo prendo dal database e vedo se è dello user che ha fatto la request
	video, err := cfg.db.GetVideo(videoID)
	if err != nil {
		respondWithError(w, 500, "Error getting the video from database: ", err)
		return
	}
	if video.UserID != userID {
		respondWithError(w, http.StatusUnauthorized, "This video is not yours", nil)
		return
	}

	//Parso i file dalla request
	const maxMemory = 10 << 20
	r.ParseMultipartForm(maxMemory)
	if err := r.ParseMultipartForm(maxMemory); err != nil {
		respondWithError(w, http.StatusBadRequest, "Error parsing multipart form", err)
		return
	}

	//creo il file (come io.Reader) e gli header
	file, header, err := r.FormFile("thumbnail")
	if err != nil {
		respondWithError(w, 500, "Error getting the file: ", err)
		return
	}
	defer file.Close()

	//estraggo l'header Content-Type e verifico che sia un jpeg o un png
	mediaType, _, err := mime.ParseMediaType(header.Header.Get("Content-Type"))
	if err != nil {
		respondWithError(w, http.StatusBadRequest, "Invalid media type", err)
		return
	}
	if mediaType != "image/jpeg" && mediaType != "image/png" {
		respondWithError(w, 400, "invalid media type", nil)
		return
	}

	//metto il file nella cartella assets
	file_extention := getFileExtention(mediaType)
	numero_casuale := make([]byte, 32)
	rand.Read(numero_casuale)
	nome_file := base64.RawURLEncoding.EncodeToString(numero_casuale)
	percorso := filepath.Join(cfg.assetsRoot, nome_file+"."+file_extention)
	immagine, err := os.Create(percorso)
	if err != nil {
		respondWithError(w, 500, "Error creating the file: ", err)
		return
	}
	defer immagine.Close()
	_, err = io.Copy(immagine, file)
	if err != nil {
		respondWithError(w, 500, "Error coping the image in assets: ", err)
		return
	}

	//modifico l'url dell'immagine del video e lo updato
	thumbURL := fmt.Sprintf("http://localhost:%s/assets/%s.%s", cfg.port, nome_file, file_extention)
	video.ThumbnailURL = &thumbURL
	err = cfg.db.UpdateVideo(video)
	if err != nil {
		respondWithError(w, 500, "Error updating videos parameters: ", err)
		return
	}

	respondWithJSON(w, http.StatusOK, video)
}

func getFileExtention(mediaType string) string {
	extention_mirrored := ""
	for i := (len(mediaType) - 1); i >= 0; i-- {
		if mediaType[i] == '/' {
			break
		}
		extention_mirrored = extention_mirrored + string(mediaType[i])
	}

	extention := ""
	for i := len(extention_mirrored) - 1; i >= 0; i-- {
		extention = extention + string(extention_mirrored[i])
	}

	return extention
}
