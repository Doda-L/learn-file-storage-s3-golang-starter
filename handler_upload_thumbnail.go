package main

import (
	"fmt"
	"net/http"

	"github.com/bootdotdev/learn-file-storage-s3-golang-starter/internal/auth"
	"github.com/google/uuid"
	"io"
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
	//Parso i file dalla request
	const maxMemory = 10 << 20
	r.ParseMultipartForm(maxMemory)

	//creo il file (come io.Reader) e gli header
	file, header, err := r.FormFile("thumbnail")
	if err != nil {
		respondWithError(w, 500, "Error getting the file: ", err)
		return
	}
	defer file.Close()

	//estraggo i dati del file e l'header Content-Type
	mediaType := header.Header.Get("Content-Type")
	data, err := io.ReadAll(file)
	if err != nil {
		respondWithError(w, 500, "Error reading the file: ", err)
		return
	}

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

	//creo la thumbnail struct
	thumb := thumbnail{
		data:      data,
		mediaType: mediaType,
	}

	//aggiungo la thumbnail alla global map delle thumbnails
	videoThumbnails[videoID] = thumb

	//modifico l'url dell'immagine del video e lo updato
	thumbURL := fmt.Sprintf("http://localhost:%v/api/thumbnails/%v", cfg.port, video.ID.String())
	video.ThumbnailURL = &thumbURL
	err = cfg.db.UpdateVideo(video)
	if err != nil {
		respondWithError(w, 500, "Error updating videos parameters: ", err)
		return
	}

	respondWithJSON(w, http.StatusOK, video)
}
